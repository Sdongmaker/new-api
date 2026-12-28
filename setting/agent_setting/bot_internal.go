package agent_setting

import (
	"crypto/sha256"
	"fmt"
	"net/netip"
	"os"
	"strings"
	"sync"
)

const (
	BotInternalMinSecretLength          = 32
	BotInternalDefaultRateLimitPerMin   = 300
	BotInternalDefaultAuthFailLimit     = 10
	BotInternalAuthFailWindowSecondsVal = 15 * 60
)

type botInternalRuntimeConfig struct {
	enabled          bool
	secretTooShort   bool
	secretDigest     [32]byte
	allowlistEnabled bool
	allowlistErr     error
	allowedPrefixes  []netip.Prefix
	rateLimitPerMin  int
	authFailLimit    int
}

var (
	botInternalMu  sync.RWMutex
	botInternalCfg botInternalRuntimeConfig
)

func init() {
	ReloadBotInternalFromEnv()
}

// ReloadBotInternalFromEnv parses BOT_INTERNAL_* environment variables.
// Secrets are hashed immediately and never logged or exposed.
func ReloadBotInternalFromEnv() {
	rawSecret := strings.TrimSpace(os.Getenv("BOT_INTERNAL_SECRET"))
	next := botInternalRuntimeConfig{
		rateLimitPerMin: parsePositiveIntOrDefault(os.Getenv("BOT_INTERNAL_RATE_LIMIT_PER_MIN"), BotInternalDefaultRateLimitPerMin, 1),
		authFailLimit:   parsePositiveIntOrDefault(os.Getenv("BOT_INTERNAL_AUTH_FAIL_LIMIT"), BotInternalDefaultAuthFailLimit, 1),
	}

	if len(rawSecret) >= BotInternalMinSecretLength {
		next.enabled = true
		next.secretDigest = sha256.Sum256([]byte(rawSecret))
	} else if len(rawSecret) > 0 {
		next.secretTooShort = true
	}

	rawAllowedIPs := strings.TrimSpace(os.Getenv("BOT_INTERNAL_ALLOWED_IPS"))
	if rawAllowedIPs != "" {
		next.allowlistEnabled = true
		prefixes, err := parseBotAllowedIPs(rawAllowedIPs)
		if err != nil {
			next.allowlistErr = err
		} else {
			next.allowedPrefixes = prefixes
		}
	}

	botInternalMu.Lock()
	botInternalCfg = next
	botInternalMu.Unlock()
}

// ReloadBotInternalConfigForTest reloads BOT_INTERNAL_* settings from the
// current environment for deterministic unit and integration tests.
func ReloadBotInternalConfigForTest() {
	ReloadBotInternalFromEnv()
}

// IsBotInternalEnabled reports whether BOT_INTERNAL_SECRET meets the minimum
// length requirement (>= 32 bytes).
func IsBotInternalEnabled() bool {
	botInternalMu.RLock()
	defer botInternalMu.RUnlock()
	return botInternalCfg.enabled
}

// BotInternalSecretTooShort reports whether BOT_INTERNAL_SECRET was configured
// but rejected for being shorter than BotInternalMinSecretLength bytes.
func BotInternalSecretTooShort() bool {
	botInternalMu.RLock()
	defer botInternalMu.RUnlock()
	return botInternalCfg.secretTooShort
}

// BotInternalSecretDigest returns the SHA-256 digest of the configured secret
// and whether the bot internal API is enabled.
func BotInternalSecretDigest() ([32]byte, bool) {
	botInternalMu.RLock()
	defer botInternalMu.RUnlock()
	return botInternalCfg.secretDigest, botInternalCfg.enabled
}

// IsBotInternalIPAllowed validates rawIP against BOT_INTERNAL_ALLOWED_IPS.
// When BOT_INTERNAL_ALLOWED_IPS is unset, all IPs are allowed (true, false).
// When BOT_INTERNAL_ALLOWED_IPS is malformed, it fails closed (false, true).
func IsBotInternalIPAllowed(rawIP string) (allowed bool, configErr bool) {
	botInternalMu.RLock()
	enabled := botInternalCfg.allowlistEnabled
	cfgErr := botInternalCfg.allowlistErr
	prefixes := botInternalCfg.allowedPrefixes
	botInternalMu.RUnlock()

	if !enabled {
		return true, false
	}
	if cfgErr != nil {
		return false, true
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(rawIP))
	if err != nil {
		return false, false
	}
	addr = addr.Unmap()
	for _, prefix := range prefixes {
		if prefix.Contains(addr) {
			return true, false
		}
	}
	return false, false
}

// BotInternalAllowlistError returns the parse error for BOT_INTERNAL_ALLOWED_IPS, if any.
func BotInternalAllowlistError() error {
	botInternalMu.RLock()
	defer botInternalMu.RUnlock()
	return botInternalCfg.allowlistErr
}

// BotInternalRateLimitPerMin returns the per-IP authenticated rate limit per minute.
func BotInternalRateLimitPerMin() int {
	botInternalMu.RLock()
	defer botInternalMu.RUnlock()
	if botInternalCfg.rateLimitPerMin <= 0 {
		return BotInternalDefaultRateLimitPerMin
	}
	return botInternalCfg.rateLimitPerMin
}

// BotInternalAuthFailLimit returns the max auth failures allowed per IP within
// the auth failure lockout window.
func BotInternalAuthFailLimit() int {
	botInternalMu.RLock()
	defer botInternalMu.RUnlock()
	if botInternalCfg.authFailLimit <= 0 {
		return BotInternalDefaultAuthFailLimit
	}
	return botInternalCfg.authFailLimit
}

// BotInternalAuthFailWindowSeconds returns the auth failure lockout window duration in seconds.
func BotInternalAuthFailWindowSeconds() int64 {
	return BotInternalAuthFailWindowSecondsVal
}

func parseBotAllowedIPs(raw string) ([]netip.Prefix, error) {
	var prefixes []netip.Prefix
	for token := range strings.SplitSeq(raw, ",") {
		entry := strings.TrimSpace(token)
		if entry == "" {
			continue
		}
		if strings.Contains(entry, "/") {
			prefix, err := netip.ParsePrefix(entry)
			if err != nil {
				return nil, fmt.Errorf("invalid CIDR entry %q in BOT_INTERNAL_ALLOWED_IPS: %w", entry, err)
			}
			// Normalize IPv4-mapped IPv6 CIDRs when possible; otherwise keep canonical masked prefix.
			addr := prefix.Addr()
			if addr.Is4In6() && prefix.Bits() >= 96 {
				prefix = netip.PrefixFrom(addr.Unmap(), prefix.Bits()-96).Masked()
			} else {
				prefix = prefix.Masked()
			}
			prefixes = append(prefixes, prefix)
			continue
		}
		addr, err := netip.ParseAddr(entry)
		if err != nil {
			return nil, fmt.Errorf("invalid IP entry %q in BOT_INTERNAL_ALLOWED_IPS: %w", entry, err)
		}
		addr = addr.Unmap()
		prefixes = append(prefixes, netip.PrefixFrom(addr, addr.BitLen()))
	}
	if len(prefixes) == 0 {
		return nil, fmt.Errorf("BOT_INTERNAL_ALLOWED_IPS contains no valid IP or CIDR entries")
	}
	return prefixes, nil
}
