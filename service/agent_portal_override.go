package service

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/gin-gonic/gin"
)

type publicAgentPortalContent struct {
	HomeMode     string                       `json:"home_mode"`
	HeroBadge    string                       `json:"hero_badge"`
	HeroTitle    string                       `json:"hero_title"`
	HeroSubtitle string                       `json:"hero_subtitle"`
	Highlights   []model.AgentPortalHighlight `json:"highlights"`
}

type publicAgentPortalConfig struct {
	Version         int                             `json:"version"`
	Theme           model.AgentPortalThemeConfig    `json:"theme"`
	Branding        model.AgentPortalBrandingConfig `json:"branding"`
	Content         publicAgentPortalContent        `json:"content"`
	Navigation      model.AgentPortalNavConfig      `json:"navigation"`
	APIGuide        model.AgentPortalAPIGuideConfig `json:"api_guide"`
	AllowOAuthLogin *bool                           `json:"allow_oauth_login,omitempty"`
}

func buildPublicPortalConfig(portal model.AgentPortalConfig) publicAgentPortalConfig {
	p := portal.WithDefaults()
	return publicAgentPortalConfig{
		Version:  p.Version,
		Theme:    p.Theme,
		Branding: p.Branding,
		Content: publicAgentPortalContent{
			HomeMode:     p.Content.HomeMode,
			HeroBadge:    p.Content.HeroBadge,
			HeroTitle:    p.Content.HeroTitle,
			HeroSubtitle: p.Content.HeroSubtitle,
			Highlights:   p.Content.Highlights,
		},
		Navigation:      p.Navigation,
		APIGuide:        p.APIGuide,
		AllowOAuthLogin: p.AllowOAuthLogin,
	}
}

func buildAgentApiInfo(snap *AgentDomainSnapshot, subdomainURL string) []map[string]any {
	portal := snap.PortalConfig.WithDefaults()
	label := strings.TrimSpace(portal.APIGuide.EndpointLabel)
	if label == "" {
		label = "Dedicated API Endpoint"
	}
	desc := strings.TrimSpace(portal.APIGuide.EndpointDescription)
	if desc == "" {
		desc = "OpenAI-compatible API endpoint"
	}
	return []map[string]any{
		{
			"url":         subdomainURL + "/v1",
			"route":       label,
			"description": desc,
			"color":       "blue",
		},
	}
}

// applyAgentPortalStatusOverrides applies subdomain leak-prevention overrides,
// header/sidebar module intersection narrowing, and public portal_config payload
// onto /api/status data for active agent subdomains.
func applyAgentPortalStatusOverrides(c *gin.Context, data gin.H, snap *AgentDomainSnapshot, subdomainURL string, safeFooter string) {
	if c != nil {
		c.Header("Vary", "Accept-Encoding, Host")
	}
	portal := snap.PortalConfig.WithDefaults()

	// Unconditionally override footer_html (prevents empty agent footer from falling back to primary footer).
	data["footer_html"] = safeFooter

	// Replace primary platform operational panels and external links.
	data["api_info_enabled"] = true
	data["api_info"] = buildAgentApiInfo(snap, subdomainURL)
	data["announcements_enabled"] = false
	delete(data, "announcements")
	data["faq_enabled"] = false
	delete(data, "faq")
	data["uptime_kuma_enabled"] = false
	data["docs_link"] = portal.Branding.DocsURL
	data["wechat_qrcode"] = ""
	data["chats"] = []any{}

	// Owner decision #1: hide primary legal documents on agent subdomains.
	data["user_agreement_enabled"] = false
	data["privacy_policy_enabled"] = false

	// Monotonic AND-intersection narrowing of header & sidebar modules (primary ∩ agent).
	data["HeaderNavModules"] = mergeAgentHeaderNavModules(data["HeaderNavModules"], portal)
	data["SidebarModulesAdmin"] = mergeAgentSidebarModules(data["SidebarModulesAdmin"], portal)

	data["agent_site"] = gin.H{
		"prefix":                     snap.Prefix,
		"brand_name":                 snap.BrandName,
		"logo_url":                   snap.LogoURL,
		"footer_html":                safeFooter,
		"contact_info":               snap.ContactInfo,
		"allow_self_register":        snap.AllowSelfRegister,
		"allow_oauth_login":          agent_setting.OAuthEnabled() && portal.EffectiveAllowOAuthLogin(),
		"allow_sub_online_topup":     snap.AllowSubOnlineTopUp,
		"enforce_api_host_isolation": snap.EnforceAPIHostIsolation,
		"portal_config":              buildPublicPortalConfig(portal),
	}
}

// ResolveAgentNotice returns the agent subdomain's notice markdown (or "" when unset)
// and true if the request targets an active agent subdomain.
func ResolveAgentNotice(c *gin.Context) (string, bool) {
	if !agent_setting.IsEnabled() {
		return "", false
	}
	domainCtx := GetAgentDomainContext(c)
	if domainCtx == nil || domainCtx.Kind != DomainKindAgent || domainCtx.Snapshot == nil {
		return "", false
	}
	return domainCtx.Snapshot.PortalConfig.WithDefaults().Content.NoticeMarkdown, true
}

// ResolveAgentAbout returns the agent subdomain's about markdown (or "" when unset)
// and true if the request targets an active agent subdomain.
func ResolveAgentAbout(c *gin.Context) (string, bool) {
	if !agent_setting.IsEnabled() {
		return "", false
	}
	domainCtx := GetAgentDomainContext(c)
	if domainCtx == nil || domainCtx.Kind != DomainKindAgent || domainCtx.Snapshot == nil {
		return "", false
	}
	return domainCtx.Snapshot.PortalConfig.WithDefaults().Content.AboutText, true
}

// ResolveAgentHomePageContent always returns ("", true) on active agent subdomains
// to prevent primary site custom HTML/iframe content from leaking.
func ResolveAgentHomePageContent(c *gin.Context) (string, bool) {
	if !IsAgentSubdomainRequest(c) {
		return "", false
	}
	return "", true
}

// IsAgentHeaderNavModuleEnabled reports whether an active agent subdomain's
// portal_config permits the given header navigation module (monotonic narrowing
// on top of the primary platform's HeaderNavModules setting). Returns true on
// non-agent requests so primary platform behavior is unaffected.
func IsAgentHeaderNavModuleEnabled(c *gin.Context, module string) bool {
	if !agent_setting.IsEnabled() {
		return true
	}
	domainCtx := GetAgentDomainContext(c)
	if domainCtx == nil || domainCtx.Kind != DomainKindAgent || domainCtx.Snapshot == nil {
		return true
	}
	portal := domainCtx.Snapshot.PortalConfig.WithDefaults()
	switch module {
	case "rankings":
		return portal.Navigation.EffectiveShowRankings()
	case "pricing":
		return portal.Navigation.EffectiveShowPricing()
	case "docs":
		return portal.Navigation.EffectiveShowDocs() && strings.TrimSpace(portal.Branding.DocsURL) != ""
	case "about":
		return portal.Navigation.EffectiveShowAbout()
	case "home":
		return portal.Navigation.EffectiveShowHome() && portal.Content.HomeMode != "redirect_login"
	default:
		return true
	}
}

type headerModuleAccess struct {
	Enabled     bool `json:"enabled"`
	RequireAuth bool `json:"requireAuth"`
}

func parseHeaderNavBool(raw any, fallback bool) bool {
	switch v := raw.(type) {
	case bool:
		return v
	case float64:
		if v == 1 {
			return true
		}
		if v == 0 {
			return false
		}
	case int:
		if v == 1 {
			return true
		}
		if v == 0 {
			return false
		}
	case string:
		s := strings.ToLower(strings.TrimSpace(v))
		if s == "true" || s == "1" {
			return true
		}
		if s == "false" || s == "0" {
			return false
		}
	}
	return fallback
}

func parseHeaderModuleAccess(raw any, fallback headerModuleAccess) headerModuleAccess {
	if m, ok := raw.(map[string]any); ok {
		return headerModuleAccess{
			Enabled:     parseHeaderNavBool(m["enabled"], fallback.Enabled),
			RequireAuth: parseHeaderNavBool(m["requireAuth"], fallback.RequireAuth),
		}
	}
	return headerModuleAccess{
		Enabled:     parseHeaderNavBool(raw, fallback.Enabled),
		RequireAuth: fallback.RequireAuth,
	}
}

func mergeAgentHeaderNavModules(rawPrimary any, portal model.AgentPortalConfig) string {
	home := true
	console := true
	pricing := headerModuleAccess{Enabled: true, RequireAuth: false}
	rankings := headerModuleAccess{Enabled: true, RequireAuth: false}
	docs := true
	about := true

	var parsed map[string]any
	switch v := rawPrimary.(type) {
	case string:
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			_ = common.UnmarshalJsonStr(trimmed, &parsed)
		}
	case map[string]any:
		parsed = v
	}
	if parsed != nil {
		if val, ok := parsed["home"]; ok {
			home = parseHeaderNavBool(val, home)
		}
		if val, ok := parsed["console"]; ok {
			console = parseHeaderNavBool(val, console)
		}
		if val, ok := parsed["pricing"]; ok {
			pricing = parseHeaderModuleAccess(val, pricing)
		}
		if val, ok := parsed["rankings"]; ok {
			rankings = parseHeaderModuleAccess(val, rankings)
		}
		if val, ok := parsed["docs"]; ok {
			docs = parseHeaderNavBool(val, docs)
		}
		if val, ok := parsed["about"]; ok {
			about = parseHeaderNavBool(val, about)
		}
	}

	nav := portal.Navigation
	home = home && nav.EffectiveShowHome() && portal.Content.HomeMode != "redirect_login"
	pricing.Enabled = pricing.Enabled && nav.EffectiveShowPricing()
	rankings.Enabled = rankings.Enabled && nav.EffectiveShowRankings()
	docs = docs && nav.EffectiveShowDocs() && strings.TrimSpace(portal.Branding.DocsURL) != ""
	about = about && nav.EffectiveShowAbout()

	out := map[string]any{
		"home":     home,
		"console":  console,
		"pricing":  pricing,
		"rankings": rankings,
		"docs":     docs,
		"about":    about,
	}
	b, err := common.Marshal(out)
	if err != nil {
		return ""
	}
	return string(b)
}

func defaultPrimarySidebarSections() map[string]map[string]bool {
	return map[string]map[string]bool{
		"chat": {
			"enabled":    true,
			"playground": true,
			"chat":       true,
		},
		"console": {
			"enabled":    true,
			"detail":     true,
			"token":      true,
			"log":        true,
			"audit":      true,
			"midjourney": true,
			"task":       true,
		},
		"personal": {
			"enabled":  true,
			"topup":    true,
			"personal": true,
			"security": true,
		},
		"admin": {
			"enabled":      true,
			"channel":      true,
			"models":       true,
			"redemption":   true,
			"user":         true,
			"setting":      true,
			"subscription": true,
		},
	}
}

func mergeAgentSidebarModules(rawPrimary any, portal model.AgentPortalConfig) string {
	sections := defaultPrimarySidebarSections()

	var parsed map[string]map[string]any
	switch v := rawPrimary.(type) {
	case string:
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			_ = common.UnmarshalJsonStr(trimmed, &parsed)
		}
	case map[string]map[string]any:
		parsed = v
	}
	for secName, secMap := range parsed {
		dst, exists := sections[secName]
		if !exists {
			dst = make(map[string]bool, len(secMap))
			sections[secName] = dst
		}
		for k, val := range secMap {
			if b, ok := val.(bool); ok {
				dst[k] = b
			}
		}
	}

	hidden := make(map[string]bool)
	switch portal.Navigation.SidebarPreset {
	case "image_focus":
		hidden["chat"] = true
	case "minimal":
		hidden["playground"] = true
		hidden["chat"] = true
		hidden["audit"] = true
		hidden["midjourney"] = true
		hidden["task"] = true
	}
	for _, mod := range portal.Navigation.HiddenSidebarModules {
		switch mod {
		case "playground", "chat", "audit", "midjourney", "task":
			hidden[mod] = true
		}
	}

	if hidden["playground"] {
		sections["chat"]["playground"] = false
	}
	if hidden["chat"] {
		sections["chat"]["chat"] = false
	}
	if !sections["chat"]["playground"] && !sections["chat"]["chat"] {
		sections["chat"]["enabled"] = false
	}
	if hidden["audit"] {
		sections["console"]["audit"] = false
	}
	if hidden["midjourney"] {
		sections["console"]["midjourney"] = false
	}
	if hidden["task"] {
		sections["console"]["task"] = false
	}

	b, err := common.Marshal(sections)
	if err != nil {
		return ""
	}
	return string(b)
}
