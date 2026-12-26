package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
)

const agentRelayContextKey = "agent_relay_ctx"

var agentDailyLocation = func() *time.Location {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return time.FixedZone("CST", 8*3600)
	}
	return loc
}()

type AgentRelayContext struct {
	IsAgentSelf            bool
	IsSubUser              bool
	Agent                  *model.Agent
	SubUser                *model.AgentSubUser
	EffectiveAllowedModels []string
	EffectiveAllowedGroups []string
}

func SetAgentRelayContext(c *gin.Context, ctx *AgentRelayContext) {
	if c == nil || ctx == nil {
		return
	}
	c.Set(agentRelayContextKey, ctx)
}

func GetAgentRelayContext(c *gin.Context) *AgentRelayContext {
	if c == nil {
		return nil
	}
	if v, ok := c.Get(agentRelayContextKey); ok {
		if ctx, ok := v.(*AgentRelayContext); ok {
			return ctx
		}
	}
	return nil
}

// ResolveAgentRelayContextForUser loads the agent or sub-user relationship for userID.
// Returns (nil, nil) when userID is a regular platform user (not agent or sub-user).
func ResolveAgentRelayContextForUser(userID int) (*AgentRelayContext, error) {
	if !agent_setting.IsEnabled() || userID <= 0 || model.DB == nil {
		return nil, nil
	}
	if sub, err := model.GetAgentSubUserByUserID(userID); err == nil && sub != nil {
		agent, err := model.GetAgentByID(sub.AgentID)
		if err != nil {
			return nil, err
		}
		return &AgentRelayContext{
			IsSubUser:              true,
			Agent:                  agent,
			SubUser:                sub,
			EffectiveAllowedModels: IntersectAllowedLists(agent.AllowedModels, sub.AllowedModels),
			EffectiveAllowedGroups: IntersectAllowedLists(agent.AllowedGroups, sub.AllowedGroups),
		}, nil
	} else if err != nil && !errors.Is(err, model.ErrAgentSubUserNotFound) {
		return nil, err
	}

	if agent, err := model.GetAgentByUserID(userID); err == nil && agent != nil {
		return &AgentRelayContext{
			IsAgentSelf:            true,
			Agent:                  agent,
			EffectiveAllowedModels: slices.Clone([]string(agent.AllowedModels)),
			EffectiveAllowedGroups: slices.Clone([]string(agent.AllowedGroups)),
		}, nil
	} else if err != nil && !errors.Is(err, model.ErrAgentNotFound) {
		return nil, err
	}
	return nil, nil
}

// IntersectAllowedLists intersects an agent-level whitelist with a sub-user
// whitelist. An empty list means "unrestricted / inherit parent".
func IntersectAllowedLists(parent, child []string) []string {
	if len(parent) == 0 && len(child) == 0 {
		return nil
	}
	if len(parent) == 0 {
		out := slices.Clone(child)
		slices.Sort(out)
		return out
	}
	if len(child) == 0 {
		out := slices.Clone(parent)
		slices.Sort(out)
		return out
	}
	parentSet := make(map[string]struct{}, len(parent))
	for _, p := range parent {
		parentSet[p] = struct{}{}
	}
	out := make([]string, 0, len(child))
	for _, c := range child {
		if _, ok := parentSet[c]; ok {
			out = append(out, c)
		}
	}
	slices.Sort(out)
	return out
}

// IsModelAllowedByWhitelist reports whether modelName is permitted by whitelist
// (empty whitelist means unrestricted). Matches exact name or routing canonical name.
func IsModelAllowedByWhitelist(whitelist []string, modelName string) bool {
	if len(whitelist) == 0 {
		return true
	}
	if slices.Contains(whitelist, modelName) {
		return true
	}
	matched := ratio_setting.RoutingMatchModelName(modelName)
	return matched != "" && slices.Contains(whitelist, matched)
}

// IsGroupAllowedByWhitelist reports whether group is permitted by whitelist.
func IsGroupAllowedByWhitelist(whitelist []string, group string) bool {
	if len(whitelist) == 0 {
		return true
	}
	return slices.Contains(whitelist, group)
}

// FilterModelsForAgentContext filters a list of model names by agent/sub-user whitelist.
func FilterModelsForAgentContext(c *gin.Context, userID int, models []string) []string {
	if !agent_setting.IsEnabled() || len(models) == 0 {
		return models
	}
	relayCtx := GetAgentRelayContext(c)
	if relayCtx == nil && userID > 0 {
		relayCtx, _ = ResolveAgentRelayContextForUser(userID)
	}
	if relayCtx != nil {
		if len(relayCtx.EffectiveAllowedModels) == 0 {
			return models
		}
		out := make([]string, 0, len(models))
		for _, m := range models {
			if IsModelAllowedByWhitelist(relayCtx.EffectiveAllowedModels, m) {
				out = append(out, m)
			}
		}
		return out
	}
	// Anonymous request on agent subdomain: apply agent's allowed models.
	domainCtx := GetAgentDomainContext(c)
	if domainCtx != nil && domainCtx.Kind == DomainKindAgent && domainCtx.Snapshot != nil && len(domainCtx.Snapshot.AllowedModels) > 0 {
		out := make([]string, 0, len(models))
		for _, m := range models {
			if IsModelAllowedByWhitelist(domainCtx.Snapshot.AllowedModels, m) {
				out = append(out, m)
			}
		}
		return out
	}
	return models
}

// IsModelAllowedForAgentContext checks a single model against the active agent/sub-user whitelist.
func IsModelAllowedForAgentContext(c *gin.Context, userID int, modelName string) bool {
	if !agent_setting.IsEnabled() {
		return true
	}
	relayCtx := GetAgentRelayContext(c)
	if relayCtx == nil && userID > 0 {
		relayCtx, _ = ResolveAgentRelayContextForUser(userID)
	}
	if relayCtx != nil {
		return IsModelAllowedByWhitelist(relayCtx.EffectiveAllowedModels, modelName)
	}
	domainCtx := GetAgentDomainContext(c)
	if domainCtx != nil && domainCtx.Kind == DomainKindAgent && domainCtx.Snapshot != nil {
		return IsModelAllowedByWhitelist(domainCtx.Snapshot.AllowedModels, modelName)
	}
	return true
}

func agentDailyKey(subUserID int, now time.Time) (key string, dayStartUnix int64) {
	local := now.In(agentDailyLocation)
	dayStart := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, agentDailyLocation)
	return fmt.Sprintf("agent:sub:daily:%d:%s", subUserID, local.Format("20060102")), dayStart.Unix()
}

// GetSubUserDailyConsumedQuota returns today's net retail quota consumed by subUserID.
func GetSubUserDailyConsumedQuota(subUserID int) (int64, error) {
	if subUserID <= 0 || model.DB == nil {
		return 0, nil
	}
	now := time.Now()
	redisKey, dayStart := agentDailyKey(subUserID, now)
	if common.RedisEnabled && common.RDB != nil {
		raw, err := common.RDB.Get(context.Background(), redisKey).Result()
		if err == nil {
			if v, parseErr := strconv.ParseInt(strings.TrimSpace(raw), 10, 64); parseErr == nil {
				return max(v, 0), nil
			}
		}
	}
	var sum int64
	if err := model.DB.Model(&model.AgentProfitRecord{}).
		Where("sub_user_id = ? AND status IN ? AND created_at >= ?", subUserID, []string{model.AgentProfitStatusPending, model.AgentProfitStatusSettled}, dayStart).
		Select("COALESCE(SUM(retail_quota), 0)").
		Scan(&sum).Error; err != nil {
		return 0, err
	}
	if common.RedisEnabled && common.RDB != nil {
		_ = common.RDB.Set(context.Background(), redisKey, sum, 48*time.Hour).Err()
	}
	return max(sum, 0), nil
}

// AdjustSubUserDailyConsumedQuota adjusts the cached daily retail counter on consumption/refund.
func AdjustSubUserDailyConsumedQuota(subUserID int, delta int64) {
	if subUserID <= 0 || delta == 0 || !common.RedisEnabled || common.RDB == nil {
		return
	}
	redisKey, _ := agentDailyKey(subUserID, time.Now())
	ctx := context.Background()
	exists, err := common.RDB.Exists(ctx, redisKey).Result()
	if err != nil || exists == 0 {
		return
	}
	_ = common.RDB.IncrBy(ctx, redisKey, delta).Err()
	_ = common.RDB.Expire(ctx, redisKey, 48*time.Hour).Err()
}

// GetSubUserTotalConsumedQuota returns cumulative net consumed quota for subUserID.
func GetSubUserTotalConsumedQuota(subUserID int) (int64, error) {
	if subUserID <= 0 || model.DB == nil {
		return 0, nil
	}
	used, err := model.GetUserUsedQuota(subUserID)
	if err != nil {
		return 0, err
	}
	return int64(used), nil
}
