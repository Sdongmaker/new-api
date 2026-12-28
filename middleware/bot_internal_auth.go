package middleware

import (
	"container/list"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
)

const (
	BotInternalMaxBodyBytes  int64 = 64 * 1024
	botInternalSecretHeader        = "X-Bot-Secret"
	botInternalAuthFailMark        = "BI_AF"
	botInternalRateLimitMark       = "BI_RL"
	botMaxInMemoryBuckets          = 16384
	botInMemorySweepInterval       = 30 * time.Second
)

type botFixedWindowBucket struct {
	key       string
	count     int
	expiresAt time.Time
}

type botFixedWindowStore struct {
	mu        sync.Mutex
	buckets   map[string]*list.Element
	order     *list.List
	lastSweep time.Time
}

func (s *botFixedWindowStore) reset() {
	s.mu.Lock()
	s.buckets = make(map[string]*list.Element)
	s.order = list.New()
	s.lastSweep = time.Time{}
	s.mu.Unlock()
}

func (s *botFixedWindowStore) len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.buckets)
}

func (s *botFixedWindowStore) isExceeded(key string, limit int, now time.Time) (bool, int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.buckets == nil {
		return false, 0
	}
	elem, ok := s.buckets[key]
	if !ok {
		return false, 0
	}
	b := elem.Value.(*botFixedWindowBucket)
	if !now.Before(b.expiresAt) {
		s.order.Remove(elem)
		delete(s.buckets, key)
		return false, 0
	}
	if b.count >= limit {
		rem := int64(b.expiresAt.Sub(now).Seconds())
		if rem < 1 {
			rem = 1
		}
		return true, rem
	}
	return false, 0
}

func (s *botFixedWindowStore) sweepExpiredLocked(now time.Time) {
	if s.order == nil {
		return
	}
	for elem := s.order.Front(); elem != nil; {
		next := elem.Next()
		b := elem.Value.(*botFixedWindowBucket)
		if !now.Before(b.expiresAt) {
			s.order.Remove(elem)
			delete(s.buckets, b.key)
		}
		elem = next
	}
	s.lastSweep = now
}

func (s *botFixedWindowStore) increment(key string, windowSeconds int64, now time.Time) (int, int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.buckets == nil {
		s.buckets = make(map[string]*list.Element)
		s.order = list.New()
	}

	if elem, ok := s.buckets[key]; ok {
		b := elem.Value.(*botFixedWindowBucket)
		if !now.Before(b.expiresAt) {
			b.count = 1
			b.expiresAt = now.Add(time.Duration(windowSeconds) * time.Second)
			s.order.MoveToBack(elem)
			return b.count, windowSeconds
		}
		b.count++
		s.order.MoveToBack(elem)
		rem := int64(b.expiresAt.Sub(now).Seconds())
		if rem < 1 {
			rem = 1
		}
		return b.count, rem
	}

	if len(s.buckets) >= botMaxInMemoryBuckets {
		if s.lastSweep.IsZero() || now.Sub(s.lastSweep) >= botInMemorySweepInterval {
			s.sweepExpiredLocked(now)
		}
		for len(s.buckets) >= botMaxInMemoryBuckets {
			oldest := s.order.Front()
			if oldest == nil {
				break
			}
			b := oldest.Value.(*botFixedWindowBucket)
			s.order.Remove(oldest)
			delete(s.buckets, b.key)
		}
	}

	b := &botFixedWindowBucket{
		key:       key,
		count:     1,
		expiresAt: now.Add(time.Duration(windowSeconds) * time.Second),
	}
	elem := s.order.PushBack(b)
	s.buckets[key] = elem
	return b.count, windowSeconds
}

var (
	botAuthFailStore  botFixedWindowStore
	botRateLimitStore botFixedWindowStore
)

// ResetBotInternalRateLimitersForTest clears in-memory lockout and rate-limit
// windows for deterministic unit testing.
func ResetBotInternalRateLimitersForTest() {
	botAuthFailStore.reset()
	botRateLimitStore.reset()
}

// BotInternalAuth protects /api/internal/bot/* using a high-entropy static
// X-Bot-Secret header, optional IP/CIDR allowlist, brute-force failure lockout,
// dedicated post-auth rate limiting, and a 64 KB request body cap.
func BotInternalAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		expectedDigest, enabled := agent_setting.BotInternalSecretDigest()
		if !enabled {
			writeBotInternalAuthError(c, http.StatusServiceUnavailable, "BOT_INTERNAL_DISABLED", "内部 Bot 接口未启用")
			return
		}

		clientIP := c.ClientIP()
		allowed, cfgErr := agent_setting.IsBotInternalIPAllowed(clientIP)
		if cfgErr {
			logger.LogError(c.Request.Context(), common.LogText("bot internal IP allowlist configuration error: %v", agent_setting.BotInternalAllowlistError()))
			writeBotInternalAuthError(c, http.StatusForbidden, "BOT_IP_FORBIDDEN", "当前来源 IP 无权访问内部接口")
			return
		}
		if !allowed {
			writeBotInternalAuthError(c, http.StatusForbidden, "BOT_IP_FORBIDDEN", "当前来源 IP 无权访问内部接口")
			return
		}

		failLimit := agent_setting.BotInternalAuthFailLimit()
		failWindow := agent_setting.BotInternalAuthFailWindowSeconds()
		locked, retryAfter, err := isBotAuthLockedOut(c.Request.Context(), clientIP, failLimit, failWindow)
		if err != nil {
			if requestCanceledByClient(c, err) {
				c.AbortWithStatus(statusClientClosedRequest)
				return
			}
			logger.LogError(c.Request.Context(), common.LogText("bot internal auth lockout check failed: %v", err))
			writeBotInternalAuthError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "内部服务异常，请稍后重试")
			return
		}
		if locked {
			writeBotInternalRateLimited(c, retryAfter)
			return
		}

		// Read ONLY from X-Bot-Secret header; never accept query string secrets.
		provided := c.GetHeader(botInternalSecretHeader)
		if provided == "" {
			recordBotAuthFailure(c.Request.Context(), clientIP, failWindow)
			writeBotInternalAuthError(c, http.StatusUnauthorized, "BOT_UNAUTHORIZED", "内部接口鉴权失败")
			return
		}
		providedDigest := sha256.Sum256([]byte(provided))
		if subtle.ConstantTimeCompare(providedDigest[:], expectedDigest[:]) != 1 {
			recordBotAuthFailure(c.Request.Context(), clientIP, failWindow)
			writeBotInternalAuthError(c, http.StatusUnauthorized, "BOT_UNAUTHORIZED", "内部接口鉴权失败")
			return
		}

		rateLimit := agent_setting.BotInternalRateLimitPerMin()
		rlAllowed, rlRetryAfter, rlErr := takeBotInternalRateLimit(c.Request.Context(), clientIP, rateLimit, 60)
		if rlErr != nil {
			if requestCanceledByClient(c, rlErr) {
				c.AbortWithStatus(statusClientClosedRequest)
				return
			}
			logger.LogError(c.Request.Context(), common.LogText("bot internal rate limit check failed: %v", rlErr))
			writeBotInternalAuthError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "内部服务异常，请稍后重试")
			return
		}
		if !rlAllowed {
			writeBotInternalRateLimited(c, rlRetryAfter)
			return
		}

		if c.Request.ContentLength > BotInternalMaxBodyBytes {
			writeBotInternalAuthError(c, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "请求体超过最大长度限制")
			return
		}
		if c.Request.Body != nil {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, BotInternalMaxBodyBytes)
		}

		c.Next()
	}
}

func writeBotInternalAuthError(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, gin.H{
		"success": false,
		"code":    code,
		"message": message,
	})
}

func writeBotInternalRateLimited(c *gin.Context, retryAfterSeconds int64) {
	if retryAfterSeconds <= 0 {
		retryAfterSeconds = 1
	}
	c.Header("Retry-After", strconv.FormatInt(retryAfterSeconds, 10))
	writeBotInternalAuthError(c, http.StatusTooManyRequests, "RATE_LIMITED", "请求过于频繁，请稍后重试")
}

func isBotAuthLockedOut(ctx context.Context, clientIP string, limit int, windowSeconds int64) (bool, int64, error) {
	if common.RedisEnabled {
		if common.RDB == nil {
			return false, 0, fmt.Errorf("Redis client is not initialized")
		}
		key := redisIPRateLimitKey(botInternalAuthFailMark, clientIP)
		raw, err := common.RDB.Get(ctx, key).Result()
		if err == redis.Nil {
			return false, 0, nil
		}
		if err != nil {
			return false, 0, err
		}
		count, parseErr := strconv.Atoi(raw)
		if parseErr != nil || count < limit {
			return false, 0, nil
		}
		ttl, ttlErr := common.RDB.TTL(ctx, key).Result()
		if ttlErr != nil || ttl <= 0 {
			return true, windowSeconds, nil
		}
		retryAfter := int64(ttl.Seconds())
		if retryAfter < 1 {
			retryAfter = 1
		}
		return true, retryAfter, nil
	}
	locked, retryAfter := botAuthFailStore.isExceeded(clientIP, limit, time.Now())
	return locked, retryAfter, nil
}

func recordBotAuthFailure(ctx context.Context, clientIP string, windowSeconds int64) {
	if common.RedisEnabled {
		if common.RDB == nil {
			return
		}
		key := redisIPRateLimitKey(botInternalAuthFailMark, clientIP)
		// Reuse atomic INCR+EXPIRE fixed-window script; maxRequestNum is irrelevant here.
		_, _, _, _ = redisFixedWindowTake(ctx, key, agent_setting.BotInternalAuthFailLimit(), windowSeconds)
		return
	}
	botAuthFailStore.increment(clientIP, windowSeconds, time.Now())
}

func takeBotInternalRateLimit(ctx context.Context, clientIP string, limit int, windowSeconds int64) (bool, int64, error) {
	if common.RedisEnabled {
		allowed, _, ttlSeconds, err := redisFixedWindowTake(
			ctx,
			redisIPRateLimitKey(botInternalRateLimitMark, clientIP),
			limit,
			windowSeconds,
		)
		return allowed, ttlSeconds, err
	}
	count, rem := botRateLimitStore.increment(clientIP, windowSeconds, time.Now())
	return count <= limit, rem, nil
}
