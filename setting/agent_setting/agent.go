package agent_setting

import (
	"errors"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
)

var (
	ErrInvalidSubdomainPrefix  = errors.New("invalid subdomain prefix")
	ErrReservedSubdomainPrefix = errors.New("subdomain prefix is reserved")
)

var (
	subdomainLabelRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,30}[a-z0-9]$`)
	allDigitsRe      = regexp.MustCompile(`^[0-9]+$`)
)

// builtinReservedPrefixes protects infrastructure, protocol, and platform brand subdomains.
var builtinReservedPrefixes = []string{
	"www", "new", "api", "app", "admin", "root", "auth", "login", "sso", "oauth",
	"mail", "smtp", "imap", "pop", "ns1", "ns2", "dns", "cdn", "static", "assets",
	"img", "media", "files", "status", "monitor", "metrics", "grafana", "docs", "doc",
	"help", "support", "blog", "shop", "pay", "billing", "dev", "test", "staging",
	"stage", "beta", "alpha", "demo", "sandbox", "internal", "vpn", "ssh", "ftp",
	"git", "gitlab", "ci", "cd", "registry", "docker", "k8s", "db", "redis", "pg",
	"mysql", "proxy", "gateway", "relay", "agent", "agents", "reseller", "console",
	"dashboard", "portal", "28", "system", "security", "abuse", "postmaster",
	"webmaster", "hostmaster",
}

type Config struct {
	Enabled                   bool
	OAuthEnabled              *bool
	RootDomain                string
	PrimaryDomain             string
	EnvReservedPrefixes       []string
	ProfitSyncDelaySeconds    int
	ProfitBatchIntervalSecond int
	SelfApplyEnabled          bool
	ApplyCooldownHours        int
	ApplyMinQuota             int64
	ApplyMinUsedQuota         int64
	ApplyRequireEmail         bool
}

var (
	configMu       sync.RWMutex
	cfg            Config
	builtinSet     map[string]struct{}
	envReservedSet map[string]struct{}
)

func init() {
	builtinSet = make(map[string]struct{}, len(builtinReservedPrefixes))
	for _, p := range builtinReservedPrefixes {
		builtinSet[p] = struct{}{}
	}
	ReloadFromEnv()
}

// ReloadFromEnv loads agent settings from environment variables.
func ReloadFromEnv() {
	enabled := strings.EqualFold(strings.TrimSpace(os.Getenv("AGENT_ENABLED")), "true")
	oauthEnabled := parseBoolOrDefault(os.Getenv("AGENT_OAUTH_ENABLED"), true)
	rootDomain := normalizeDomain(os.Getenv("AGENT_ROOT_DOMAIN"))
	if rootDomain == "" {
		rootDomain = "28.al"
	}
	primaryDomain := normalizeDomain(os.Getenv("AGENT_PRIMARY_DOMAIN"))
	if primaryDomain == "" {
		primaryDomain = "new.28.al"
	}
	syncDelay := parsePositiveIntOrDefault(os.Getenv("AGENT_PROFIT_SYNC_DELAY_SECONDS"), 5, 0)
	batchInterval := parsePositiveIntOrDefault(os.Getenv("AGENT_PROFIT_BATCH_INTERVAL_SECONDS"), 15, 1)
	selfApplyEnabled := parseBoolOrDefault(os.Getenv("AGENT_SELF_APPLY_ENABLED"), true)
	applyCooldownHours := parsePositiveIntOrDefault(os.Getenv("AGENT_APPLY_COOLDOWN_HOURS"), 24, 0)
	applyMinQuota := parsePositiveInt64OrDefault(os.Getenv("AGENT_APPLY_MIN_QUOTA"), 0, 0)
	applyMinUsedQuota := parsePositiveInt64OrDefault(os.Getenv("AGENT_APPLY_MIN_USED_QUOTA"), 0, 0)
	applyRequireEmail := parseBoolOrDefault(os.Getenv("AGENT_APPLY_REQUIRE_EMAIL"), false)

	envPrefixes := parsePrefixList(os.Getenv("AGENT_RESERVED_PREFIXES"))

	SetConfig(Config{
		Enabled:                   enabled,
		OAuthEnabled:              boolPtr(oauthEnabled),
		RootDomain:                rootDomain,
		PrimaryDomain:             primaryDomain,
		EnvReservedPrefixes:       envPrefixes,
		ProfitSyncDelaySeconds:    syncDelay,
		ProfitBatchIntervalSecond: batchInterval,
		SelfApplyEnabled:          selfApplyEnabled,
		ApplyCooldownHours:        applyCooldownHours,
		ApplyMinQuota:             applyMinQuota,
		ApplyMinUsedQuota:         applyMinUsedQuota,
		ApplyRequireEmail:         applyRequireEmail,
	})
}

// SetConfig replaces the runtime agent configuration (primarily for initialization and tests).
func SetConfig(next Config) {
	next.RootDomain = normalizeDomain(next.RootDomain)
	if next.RootDomain == "" {
		next.RootDomain = "28.al"
	}
	next.PrimaryDomain = normalizeDomain(next.PrimaryDomain)
	if next.PrimaryDomain == "" {
		next.PrimaryDomain = "new.28.al"
	}
	if next.ProfitSyncDelaySeconds < 0 {
		next.ProfitSyncDelaySeconds = 0
	}
	if next.ProfitBatchIntervalSecond <= 0 {
		next.ProfitBatchIntervalSecond = 15
	}
	if next.ApplyCooldownHours < 0 {
		next.ApplyCooldownHours = 24
	}
	if next.ApplyMinQuota < 0 {
		next.ApplyMinQuota = 0
	}
	if next.ApplyMinUsedQuota < 0 {
		next.ApplyMinUsedQuota = 0
	}
	if next.OAuthEnabled == nil {
		next.OAuthEnabled = boolPtr(true)
	} else {
		next.OAuthEnabled = boolPtr(*next.OAuthEnabled)
	}

	cleanedEnv := make([]string, 0, len(next.EnvReservedPrefixes))
	nextEnvSet := make(map[string]struct{}, len(next.EnvReservedPrefixes))
	for _, raw := range next.EnvReservedPrefixes {
		p := strings.ToLower(strings.TrimSpace(raw))
		if p == "" {
			continue
		}
		if _, exists := nextEnvSet[p]; !exists {
			nextEnvSet[p] = struct{}{}
			cleanedEnv = append(cleanedEnv, p)
		}
	}
	slices.Sort(cleanedEnv)
	next.EnvReservedPrefixes = cleanedEnv

	configMu.Lock()
	cfg = next
	envReservedSet = nextEnvSet
	configMu.Unlock()
}

// GetConfig returns a snapshot of the current agent configuration.
func GetConfig() Config {
	configMu.RLock()
	defer configMu.RUnlock()
	out := cfg
	if cfg.OAuthEnabled != nil {
		out.OAuthEnabled = boolPtr(*cfg.OAuthEnabled)
	}
	out.EnvReservedPrefixes = slices.Clone(cfg.EnvReservedPrefixes)
	return out
}

func IsEnabled() bool {
	configMu.RLock()
	defer configMu.RUnlock()
	return cfg.Enabled
}

// OAuthEnabled reports whether brokered third-party OAuth on agent subdomains
// is globally enabled (requires AGENT_ENABLED=true and AGENT_OAUTH_ENABLED!=false).
func OAuthEnabled() bool {
	configMu.RLock()
	defer configMu.RUnlock()
	return cfg.Enabled && (cfg.OAuthEnabled == nil || *cfg.OAuthEnabled)
}

// SetOAuthEnabled toggles AGENT_OAUTH_ENABLED at runtime (primarily for tests).
func SetOAuthEnabled(enabled bool) {
	configMu.Lock()
	cfg.OAuthEnabled = boolPtr(enabled)
	configMu.Unlock()
}

func boolPtr(v bool) *bool {
	b := v
	return &b
}

func RootDomain() string {
	configMu.RLock()
	defer configMu.RUnlock()
	return cfg.RootDomain
}

func PrimaryDomain() string {
	configMu.RLock()
	defer configMu.RUnlock()
	return cfg.PrimaryDomain
}

func ProfitSyncDelaySeconds() int {
	configMu.RLock()
	defer configMu.RUnlock()
	return cfg.ProfitSyncDelaySeconds
}

func ProfitBatchIntervalSeconds() int {
	configMu.RLock()
	defer configMu.RUnlock()
	return cfg.ProfitBatchIntervalSecond
}

func IsSelfApplyEnabled() bool {
	configMu.RLock()
	defer configMu.RUnlock()
	return cfg.Enabled && cfg.SelfApplyEnabled
}

func ApplyCooldownHours() int {
	configMu.RLock()
	defer configMu.RUnlock()
	return cfg.ApplyCooldownHours
}

func ApplyMinQuota() int64 {
	configMu.RLock()
	defer configMu.RUnlock()
	return cfg.ApplyMinQuota
}

func ApplyMinUsedQuota() int64 {
	configMu.RLock()
	defer configMu.RUnlock()
	return cfg.ApplyMinUsedQuota
}

func ApplyRequireEmail() bool {
	configMu.RLock()
	defer configMu.RUnlock()
	return cfg.ApplyRequireEmail
}

// IsReservedPrefix reports whether prefix is blocked by either the built-in or env blacklist.
func IsReservedPrefix(prefix string) bool {
	p := strings.ToLower(strings.TrimSpace(prefix))
	if p == "" {
		return true
	}
	if _, ok := builtinSet[p]; ok {
		return true
	}
	configMu.RLock()
	_, ok := envReservedSet[p]
	configMu.RUnlock()
	return ok
}

// ValidateSubdomainPrefix validates and normalizes an agent subdomain prefix.
func ValidateSubdomainPrefix(raw string) (string, error) {
	p := strings.ToLower(strings.TrimSpace(raw))
	if !subdomainLabelRe.MatchString(p) {
		return "", ErrInvalidSubdomainPrefix
	}
	if strings.Contains(p, "--") || allDigitsRe.MatchString(p) {
		return "", ErrInvalidSubdomainPrefix
	}
	if IsReservedPrefix(p) {
		return "", ErrReservedSubdomainPrefix
	}
	return p, nil
}

// GetReservedPrefixes returns sorted copies of built-in, env-configured, and merged reserved prefixes.
func GetReservedPrefixes() (builtin []string, envConfigured []string, merged []string) {
	builtin = slices.Clone(builtinReservedPrefixes)
	slices.Sort(builtin)

	configMu.RLock()
	envConfigured = slices.Clone(cfg.EnvReservedPrefixes)
	configMu.RUnlock()

	seen := make(map[string]struct{}, len(builtin)+len(envConfigured))
	merged = make([]string, 0, len(builtin)+len(envConfigured))
	for _, p := range builtin {
		if _, ok := seen[p]; !ok {
			seen[p] = struct{}{}
			merged = append(merged, p)
		}
	}
	for _, p := range envConfigured {
		if _, ok := seen[p]; !ok {
			seen[p] = struct{}{}
			merged = append(merged, p)
		}
	}
	slices.Sort(merged)
	return builtin, envConfigured, merged
}

func normalizeDomain(raw string) string {
	d := strings.ToLower(strings.TrimSpace(raw))
	d = strings.TrimSuffix(d, ".")
	return d
}

func parsePrefixList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	for part := range strings.SplitSeq(raw, ",") {
		p := strings.ToLower(strings.TrimSpace(part))
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func parsePositiveIntOrDefault(raw string, def int, minVal int) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < minVal {
		return def
	}
	return v
}

func parsePositiveInt64OrDefault(raw string, def int64, minVal int64) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return def
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v < minVal {
		return def
	}
	return v
}

func parseBoolOrDefault(raw string, def bool) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return def
	}
	switch strings.ToLower(s) {
	case "true", "1", "yes", "on":
		return true
	case "false", "0", "no", "off":
		return false
	default:
		return def
	}
}
