package model

import (
	"database/sql/driver"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

const AgentPortalConfigVersion = 1

var (
	AgentPortalValidPresets = []string{
		"default",
		"anthropic",
		"simple-large",
		"underground",
		"rose-garden",
		"lake-view",
		"sunset-glow",
		"forest-whisper",
		"ocean-breeze",
		"lavender-dream",
	}
	AgentPortalValidColorModes = []string{"system", "light", "dark"}
	AgentPortalValidRadii      = []string{"default", "none", "sm", "md", "lg", "xl"}
	AgentPortalValidHomeModes  = []string{"default_branded", "structured", "redirect_login"}
	AgentPortalValidSidebars   = []string{"standard", "image_focus", "minimal"}
	AgentPortalOptionalModules = []string{"playground", "chat", "audit", "midjourney", "task"}
	AgentPortalValidScenarios  = []string{"general", "image", "chat"}
)

type AgentPortalConfig struct {
	Version         int                       `json:"version"`
	Theme           AgentPortalThemeConfig    `json:"theme"`
	Branding        AgentPortalBrandingConfig `json:"branding"`
	Content         AgentPortalContentConfig  `json:"content"`
	Navigation      AgentPortalNavConfig      `json:"navigation"`
	APIGuide        AgentPortalAPIGuideConfig `json:"api_guide"`
	AllowOAuthLogin *bool                     `json:"allow_oauth_login,omitempty"`
}

type AgentPortalThemeConfig struct {
	Preset           string `json:"preset"`
	PrimaryColor     string `json:"primary_color"`
	DefaultColorMode string `json:"default_color_mode"`
	Radius           string `json:"radius"`
}

type AgentPortalBrandingConfig struct {
	FaviconURL      string `json:"favicon_url"`
	SiteTitleSuffix string `json:"site_title_suffix"`
	LoginHeadline   string `json:"login_headline"`
	LoginSubtitle   string `json:"login_subtitle"`
	DocsURL         string `json:"docs_url"`
}

type AgentPortalHighlight struct {
	Title       string `json:"title"`
	Description string `json:"description"`
}

type AgentPortalContentConfig struct {
	HomeMode       string                 `json:"home_mode"`
	HeroBadge      string                 `json:"hero_badge"`
	HeroTitle      string                 `json:"hero_title"`
	HeroSubtitle   string                 `json:"hero_subtitle"`
	Highlights     []AgentPortalHighlight `json:"highlights"`
	NoticeMarkdown string                 `json:"notice_markdown"`
	AboutText      string                 `json:"about_text"`
}

type AgentPortalNavConfig struct {
	ShowHome             *bool    `json:"show_home,omitempty"`
	ShowPricing          *bool    `json:"show_pricing,omitempty"`
	ShowRankings         *bool    `json:"show_rankings,omitempty"`
	ShowDocs             *bool    `json:"show_docs,omitempty"`
	ShowAbout            *bool    `json:"show_about,omitempty"`
	SidebarPreset        string   `json:"sidebar_preset"`
	HiddenSidebarModules []string `json:"hidden_sidebar_modules"`
}

type AgentPortalAPIGuideConfig struct {
	PreferredScenario   string `json:"preferred_scenario"`
	EndpointLabel       string `json:"endpoint_label"`
	EndpointDescription string `json:"endpoint_description"`
	RecommendedModel    string `json:"recommended_model"`
}

func BoolPtr(v bool) *bool {
	b := v
	return &b
}

func cloneBoolPtr(src *bool, fallback bool) *bool {
	if src == nil {
		return BoolPtr(fallback)
	}
	return BoolPtr(*src)
}

func DefaultAgentPortalConfig() AgentPortalConfig {
	return AgentPortalConfig{
		Version: AgentPortalConfigVersion,
		Theme: AgentPortalThemeConfig{
			Preset:           "default",
			PrimaryColor:     "",
			DefaultColorMode: "system",
			Radius:           "default",
		},
		Branding: AgentPortalBrandingConfig{},
		Content: AgentPortalContentConfig{
			HomeMode:   "default_branded",
			Highlights: []AgentPortalHighlight{},
		},
		Navigation: AgentPortalNavConfig{
			ShowHome:             BoolPtr(true),
			ShowPricing:          BoolPtr(true),
			ShowRankings:         BoolPtr(false),
			ShowDocs:             BoolPtr(true),
			ShowAbout:            BoolPtr(false),
			SidebarPreset:        "standard",
			HiddenSidebarModules: []string{},
		},
		APIGuide: AgentPortalAPIGuideConfig{
			PreferredScenario: "general",
		},
		AllowOAuthLogin: BoolPtr(true),
	}
}

func (c AgentPortalConfig) WithDefaults() AgentPortalConfig {
	out := c
	if out.Version == 0 {
		out.Version = AgentPortalConfigVersion
	}
	if strings.TrimSpace(out.Theme.Preset) == "" {
		out.Theme.Preset = "default"
	}
	if strings.TrimSpace(out.Theme.DefaultColorMode) == "" {
		out.Theme.DefaultColorMode = "system"
	}
	if strings.TrimSpace(out.Theme.Radius) == "" {
		out.Theme.Radius = "default"
	}
	if strings.TrimSpace(out.Content.HomeMode) == "" {
		out.Content.HomeMode = "default_branded"
	}
	if out.Content.Highlights == nil {
		out.Content.Highlights = []AgentPortalHighlight{}
	} else {
		out.Content.Highlights = slices.Clone(out.Content.Highlights)
	}
	out.Navigation.ShowHome = cloneBoolPtr(out.Navigation.ShowHome, true)
	out.Navigation.ShowPricing = cloneBoolPtr(out.Navigation.ShowPricing, true)
	out.Navigation.ShowRankings = cloneBoolPtr(out.Navigation.ShowRankings, false)
	out.Navigation.ShowDocs = cloneBoolPtr(out.Navigation.ShowDocs, true)
	out.Navigation.ShowAbout = cloneBoolPtr(out.Navigation.ShowAbout, false)
	if strings.TrimSpace(out.Navigation.SidebarPreset) == "" {
		out.Navigation.SidebarPreset = "standard"
	}
	if out.Navigation.HiddenSidebarModules == nil {
		out.Navigation.HiddenSidebarModules = []string{}
	} else {
		out.Navigation.HiddenSidebarModules = slices.Clone(out.Navigation.HiddenSidebarModules)
	}
	if strings.TrimSpace(out.APIGuide.PreferredScenario) == "" {
		out.APIGuide.PreferredScenario = "general"
	}
	out.AllowOAuthLogin = cloneBoolPtr(out.AllowOAuthLogin, true)
	return out
}

// EffectiveAllowOAuthLogin returns true when brokered third-party OAuth login
// is enabled for this agent's subdomain (nil defaults to true).
func (c AgentPortalConfig) EffectiveAllowOAuthLogin() bool {
	return c.AllowOAuthLogin == nil || *c.AllowOAuthLogin
}

func (n AgentPortalNavConfig) EffectiveShowHome() bool {
	return n.ShowHome == nil || *n.ShowHome
}

func (n AgentPortalNavConfig) EffectiveShowPricing() bool {
	return n.ShowPricing == nil || *n.ShowPricing
}

func (n AgentPortalNavConfig) EffectiveShowRankings() bool {
	return n.ShowRankings != nil && *n.ShowRankings
}

func (n AgentPortalNavConfig) EffectiveShowDocs() bool {
	return n.ShowDocs == nil || *n.ShowDocs
}

func (n AgentPortalNavConfig) EffectiveShowAbout() bool {
	return n.ShowAbout != nil && *n.ShowAbout
}

// PortalConfigJSON wraps AgentPortalConfig for cross-DB TEXT storage across
// SQLite, MySQL >= 5.7.8, and PostgreSQL >= 9.6. Value always returns a string
// (never []byte) to remain compatible with PostgreSQL simple protocol.
type PortalConfigJSON AgentPortalConfig

func (p *PortalConfigJSON) Scan(val any) error {
	raw := jsonScanBytes(val)
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "" {
		*p = PortalConfigJSON(DefaultAgentPortalConfig())
		return nil
	}
	var out AgentPortalConfig
	if err := common.Unmarshal(raw, &out); err != nil {
		return err
	}
	*p = PortalConfigJSON(out.WithDefaults())
	return nil
}

func (p PortalConfigJSON) Value() (driver.Value, error) {
	normalized := AgentPortalConfig(p).WithDefaults()
	b, err := common.Marshal(normalized)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}
