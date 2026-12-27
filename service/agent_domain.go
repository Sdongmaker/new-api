package service

import (
	"context"
	"crypto/subtle"
	"errors"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/gin-gonic/gin"
)

type AgentDomainKind int

const (
	DomainKindPrimary AgentDomainKind = iota
	DomainKindAgent
	DomainKindUnavailable
	DomainKindUnknown
)

const agentDomainContextKey = "agent_domain_ctx"

type AgentDomainSnapshot struct {
	AgentID                 int64                   `json:"agent_id"`
	AgentUserID             int                     `json:"agent_user_id"`
	Code                    string                  `json:"code"`
	Name                    string                  `json:"name"`
	Status                  int                     `json:"status"`
	Prefix                  string                  `json:"prefix"`
	BrandName               string                  `json:"brand_name"`
	LogoURL                 string                  `json:"logo_url"`
	FooterHTML              string                  `json:"footer_html"`
	ContactInfo             string                  `json:"contact_info"`
	PortalConfig            model.AgentPortalConfig `json:"portal_config"`
	DefaultWholesaleRatio   string                  `json:"default_wholesale_ratio"`
	AllowedModels           []string                `json:"allowed_models"`
	AllowedGroups           []string                `json:"allowed_groups"`
	DefaultSubUserGroup     string                  `json:"default_sub_user_group"`
	DefaultTemplateID       int64                   `json:"default_template_id"`
	AllowSelfRegister       bool                    `json:"allow_self_register"`
	AllowSubOnlineTopUp     bool                    `json:"allow_sub_online_topup"`
	EnforceAPIHostIsolation bool                    `json:"enforce_api_host_isolation"`
	RegisterWelcomeQuota    int64                   `json:"register_welcome_quota"`
}

type AgentDomainContext struct {
	Kind        AgentDomainKind
	Host        string
	Prefix      string
	AgentID     int64
	AgentUserID int
	Status      int
	Snapshot    *AgentDomainSnapshot
}

type domainCacheEntry struct {
	found     bool
	snapshot  *AgentDomainSnapshot
	expiresAt time.Time
}

const (
	agentDomainPositiveTTL = 30 * time.Second
	agentDomainNegativeTTL = 15 * time.Second
)

var (
	agentDomainCacheMu sync.RWMutex
	agentDomainCache   = make(map[string]domainCacheEntry)
)

// InvalidateAgentDomainCache clears cached subdomain mappings (wired to SyncTopicAgents).
func InvalidateAgentDomainCache(_ context.Context) error {
	agentDomainCacheMu.Lock()
	clear(agentDomainCache)
	agentDomainCacheMu.Unlock()
	return nil
}

// SetAgentDomainContext attaches a resolved domain context to the Gin context.
func SetAgentDomainContext(c *gin.Context, ctx *AgentDomainContext) {
	if c == nil || ctx == nil {
		return
	}
	c.Set(agentDomainContextKey, ctx)
}

// GetAgentDomainContext returns the domain context previously stored on c,
// resolving it lazily from c.Request.Host if middleware was not mounted.
func GetAgentDomainContext(c *gin.Context) *AgentDomainContext {
	if c == nil {
		return &AgentDomainContext{Kind: DomainKindPrimary}
	}
	if v, ok := c.Get(agentDomainContextKey); ok {
		if ctx, ok := v.(*AgentDomainContext); ok && ctx != nil {
			return ctx
		}
	}
	host := ""
	if c.Request != nil {
		host = c.Request.Host
	}
	ctx := ResolveAgentHost(host)
	c.Set(agentDomainContextKey, ctx)
	return ctx
}

// IsAgentSubdomainRequest reports whether c targets an active agent subdomain.
func IsAgentSubdomainRequest(c *gin.Context) bool {
	if !agent_setting.IsEnabled() {
		return false
	}
	ctx := GetAgentDomainContext(c)
	return ctx != nil && ctx.Kind == DomainKindAgent
}

// NormalizeRequestHost strips any port, lowercases, and trims trailing dots.
func NormalizeRequestHost(rawHost string) string {
	host := strings.TrimSpace(rawHost)
	if host == "" {
		return ""
	}
	if parsedHost, _, err := net.SplitHostPort(host); err == nil {
		host = parsedHost
	} else {
		host = strings.TrimPrefix(host, "[")
		host = strings.TrimSuffix(host, "]")
	}
	host = strings.ToLower(strings.TrimSpace(host))
	host = strings.TrimSuffix(host, ".")
	return host
}

// ResolveAgentHost classifies a request Host header into primary, active agent
// subdomain, unavailable agent subdomain, or unknown host.
func ResolveAgentHost(rawHost string) *AgentDomainContext {
	host := NormalizeRequestHost(rawHost)
	if !agent_setting.IsEnabled() {
		return &AgentDomainContext{Kind: DomainKindPrimary, Host: host}
	}
	primary := agent_setting.PrimaryDomain()
	if host == "" || host == primary || host == "localhost" || net.ParseIP(host) != nil {
		return &AgentDomainContext{Kind: DomainKindPrimary, Host: host}
	}

	rootSuffix := "." + agent_setting.RootDomain()
	prefix, ok := strings.CutSuffix(host, rootSuffix)
	if !ok || prefix == "" {
		return &AgentDomainContext{Kind: DomainKindUnknown, Host: host}
	}
	// Multi-level subdomains (e.g. a.b.28.al), invalid labels, or reserved prefixes never fallback to primary.
	if strings.Contains(prefix, ".") {
		return &AgentDomainContext{Kind: DomainKindUnavailable, Host: host, Prefix: prefix}
	}
	if _, err := agent_setting.ValidateSubdomainPrefix(prefix); err != nil {
		return &AgentDomainContext{Kind: DomainKindUnavailable, Host: host, Prefix: prefix}
	}

	snap, found := lookupAgentDomainSnapshot(prefix)
	if !found || snap == nil || snap.Status != model.AgentStatusActive {
		status := 0
		var agentID int64
		var agentUserID int
		if snap != nil {
			status = snap.Status
			agentID = snap.AgentID
			agentUserID = snap.AgentUserID
		}
		return &AgentDomainContext{
			Kind:        DomainKindUnavailable,
			Host:        host,
			Prefix:      prefix,
			AgentID:     agentID,
			AgentUserID: agentUserID,
			Status:      status,
			Snapshot:    snap,
		}
	}

	return &AgentDomainContext{
		Kind:        DomainKindAgent,
		Host:        host,
		Prefix:      prefix,
		AgentID:     snap.AgentID,
		AgentUserID: snap.AgentUserID,
		Status:      snap.Status,
		Snapshot:    snap,
	}
}

func lookupAgentDomainSnapshot(prefix string) (*AgentDomainSnapshot, bool) {
	now := time.Now()
	agentDomainCacheMu.RLock()
	entry, ok := agentDomainCache[prefix]
	agentDomainCacheMu.RUnlock()
	if ok && now.Before(entry.expiresAt) {
		return entry.snapshot, entry.found
	}

	if model.DB == nil {
		return nil, false
	}
	agent, err := model.GetAgentByPrefix(prefix)
	if err != nil {
		if errors.Is(err, model.ErrAgentNotFound) {
			agentDomainCacheMu.Lock()
			agentDomainCache[prefix] = domainCacheEntry{
				found:     false,
				expiresAt: now.Add(agentDomainNegativeTTL),
			}
			agentDomainCacheMu.Unlock()
		}
		return nil, false
	}

	snap := agentToDomainSnapshot(agent)
	ttl := agentDomainPositiveTTL
	if agent.Status != model.AgentStatusActive {
		ttl = agentDomainNegativeTTL
	}
	agentDomainCacheMu.Lock()
	agentDomainCache[prefix] = domainCacheEntry{
		found:     true,
		snapshot:  snap,
		expiresAt: now.Add(ttl),
	}
	agentDomainCacheMu.Unlock()
	return snap, true
}

func agentToDomainSnapshot(agent *model.Agent) *AgentDomainSnapshot {
	if agent == nil {
		return nil
	}
	allowedModels := make([]string, len(agent.AllowedModels))
	copy(allowedModels, agent.AllowedModels)
	allowedGroups := make([]string, len(agent.AllowedGroups))
	copy(allowedGroups, agent.AllowedGroups)
	return &AgentDomainSnapshot{
		AgentID:                 agent.ID,
		AgentUserID:             agent.UserID,
		Code:                    agent.Code,
		Name:                    agent.Name,
		Status:                  agent.Status,
		Prefix:                  agent.SubdomainPrefix,
		BrandName:               agent.BrandName,
		LogoURL:                 agent.LogoURL,
		FooterHTML:              agent.FooterHTML,
		ContactInfo:             agent.ContactInfo,
		PortalConfig:            model.AgentPortalConfig(agent.PortalConfig).WithDefaults(),
		DefaultWholesaleRatio:   string(agent.DefaultWholesaleRatio),
		AllowedModels:           allowedModels,
		AllowedGroups:           allowedGroups,
		DefaultSubUserGroup:     agent.DefaultSubUserGroup,
		DefaultTemplateID:       agent.DefaultTemplateID,
		AllowSelfRegister:       agent.AllowSelfRegister != 0,
		AllowSubOnlineTopUp:     agent.AllowsSubOnlineTopUp(),
		EnforceAPIHostIsolation: agent.EnforceAPIHostIsolation != 0,
		RegisterWelcomeQuota:    agent.RegisterWelcomeQuota,
	}
}

// IsAllowedAgentSessionOrigin checks whether origin is the exact HTTPS same-origin
// of an active agent subdomain matching requestHost. Cross-subdomain origins are
// always rejected.
func IsAllowedAgentSessionOrigin(requestHost, origin string) bool {
	if !agent_setting.IsEnabled() {
		return false
	}
	host := NormalizeRequestHost(requestHost)
	if host == "" {
		return false
	}
	ctx := ResolveAgentHost(host)
	if ctx.Kind != DomainKindAgent {
		return false
	}
	expectedOrigin, err := common.NormalizeOrigin("https://" + host)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(origin), []byte(expectedOrigin)) == 1
}
