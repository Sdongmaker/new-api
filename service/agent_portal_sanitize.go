package service

import (
	"io"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const (
	MaxAgentPortalURLLen            = 512
	MaxAgentPortalTitleSuffixLen    = 60
	MaxAgentPortalLoginHeadlineLen  = 80
	MaxAgentPortalLoginSubtitleLen  = 200
	MaxAgentPortalHeroBadgeLen      = 40
	MaxAgentPortalHeroTitleLen      = 80
	MaxAgentPortalHeroSubtitleLen   = 240
	MaxAgentPortalHighlights        = 4
	MaxAgentPortalHighlightTitleLen = 40
	MaxAgentPortalHighlightDescLen  = 120
	MaxAgentPortalNoticeLen         = 2000
	MaxAgentPortalAboutLen          = 3000
	MaxAgentPortalEndpointLabelLen  = 60
	MaxAgentPortalEndpointDescLen   = 160
	MaxAgentPortalModelLen          = 100
)

var (
	agentPortalHexColorRegex = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	agentPortalModelRegex    = regexp.MustCompile(`^[a-zA-Z0-9._:/-]+$`)

	agentPrivateIPv4Nets = []net.IPNet{
		{IP: net.IPv4(0, 0, 0, 0), Mask: net.CIDRMask(8, 32)},
		{IP: net.IPv4(10, 0, 0, 0), Mask: net.CIDRMask(8, 32)},
		{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)},
		{IP: net.IPv4(127, 0, 0, 0), Mask: net.CIDRMask(8, 32)},
		{IP: net.IPv4(169, 254, 0, 0), Mask: net.CIDRMask(16, 32)},
		{IP: net.IPv4(172, 16, 0, 0), Mask: net.CIDRMask(12, 32)},
		{IP: net.IPv4(192, 0, 0, 0), Mask: net.CIDRMask(24, 32)},
		{IP: net.IPv4(192, 0, 2, 0), Mask: net.CIDRMask(24, 32)},
		{IP: net.IPv4(192, 168, 0, 0), Mask: net.CIDRMask(16, 32)},
		{IP: net.IPv4(198, 18, 0, 0), Mask: net.CIDRMask(15, 32)},
		{IP: net.IPv4(198, 51, 100, 0), Mask: net.CIDRMask(24, 32)},
		{IP: net.IPv4(203, 0, 113, 0), Mask: net.CIDRMask(24, 32)},
		{IP: net.IPv4(224, 0, 0, 0), Mask: net.CIDRMask(4, 32)},
		{IP: net.IPv4(240, 0, 0, 0), Mask: net.CIDRMask(4, 32)},
		{IP: net.IPv4(255, 255, 255, 255), Mask: net.CIDRMask(32, 32)},
	}

	agentPrivateIPv6Nets = func() []net.IPNet {
		cidrs := []string{
			"::/128",
			"::1/128",
			"::ffff:0:0/96",
			"64:ff9b::/96",
			"100::/64",
			"2001::/23",
			"2001:db8::/32",
			"fc00::/7",
			"fe80::/10",
			"ff00::/8",
		}
		nets := make([]net.IPNet, 0, len(cidrs))
		for _, c := range cidrs {
			if _, n, err := net.ParseCIDR(c); err == nil && n != nil {
				nets = append(nets, *n)
			}
		}
		return nets
	}()
)

func isPrivateOrReservedAgentIP(ip net.IP) bool {
	if ip == nil || ip.IsUnspecified() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() || ip.IsPrivate() {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		for _, n := range agentPrivateIPv4Nets {
			if n.Contains(v4) {
				return true
			}
		}
		return false
	}
	for _, n := range agentPrivateIPv6Nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// ValidateAgentHTTPSURL validates an optional agent portal URL (logo_url, favicon_url, docs_url).
// Empty strings are allowed. Non-empty URLs must use https://, have a valid public host,
// contain no userinfo or control characters, not exceed 512 runes, and not target
// localhost or private/loopback/reserved IP literals.
func ValidateAgentHTTPSURL(raw string, errMsgKey string) (string, error) {
	if containsControlChar(raw) {
		return "", common.NewMessage(errMsgKey)
	}
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return "", nil
	}
	if utf8.RuneCountInString(cleaned) > MaxAgentPortalURLLen {
		return "", common.NewMessage(errMsgKey)
	}
	u, err := url.Parse(cleaned)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Host == "" {
		return "", common.NewMessage(errMsgKey)
	}
	if u.User != nil || strings.Contains(u.Host, "@") {
		return "", common.NewMessage(errMsgKey)
	}
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(u.Hostname()), "."))
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		return "", common.NewMessage(errMsgKey)
	}
	if portStr := u.Port(); portStr != "" {
		port, err := strconv.Atoi(portStr)
		if err != nil || port < 1 || port > 65535 {
			return "", common.NewMessage(errMsgKey)
		}
	}
	if ip := net.ParseIP(host); ip != nil {
		if isPrivateOrReservedAgentIP(ip) {
			return "", common.NewMessage(errMsgKey)
		}
		return cleaned, nil
	}
	// Require a dotted public hostname (blocks bare internal hostnames like "metadata" or "redis").
	if !strings.Contains(host, ".") || strings.ContainsAny(host, " \t/\\") {
		return "", common.NewMessage(errMsgKey)
	}
	return cleaned, nil
}

// SanitizeAndValidateAgentPortalConfig strictly validates and normalizes an AgentPortalConfig.
func SanitizeAndValidateAgentPortalConfig(in *model.AgentPortalConfig) (model.AgentPortalConfig, error) {
	if in == nil {
		return model.DefaultAgentPortalConfig(), nil
	}
	if in.Version != 0 && in.Version != model.AgentPortalConfigVersion {
		return model.AgentPortalConfig{}, common.NewMessage("Unsupported portal configuration version")
	}
	cfg := in.WithDefaults()
	cfg.Version = model.AgentPortalConfigVersion

	// 1. Theme
	cfg.Theme.Preset = strings.ToLower(strings.TrimSpace(cfg.Theme.Preset))
	if cfg.Theme.Preset == "" {
		cfg.Theme.Preset = "default"
	}
	if !slices.Contains(model.AgentPortalValidPresets, cfg.Theme.Preset) {
		return model.AgentPortalConfig{}, common.NewMessage("Invalid theme preset")
	}

	cfg.Theme.PrimaryColor = strings.TrimSpace(cfg.Theme.PrimaryColor)
	if cfg.Theme.PrimaryColor != "" {
		if !agentPortalHexColorRegex.MatchString(cfg.Theme.PrimaryColor) {
			return model.AgentPortalConfig{}, common.NewMessage("Primary color must be a valid 6-digit hex color")
		}
		cfg.Theme.PrimaryColor = strings.ToLower(cfg.Theme.PrimaryColor)
	}

	cfg.Theme.DefaultColorMode = strings.ToLower(strings.TrimSpace(cfg.Theme.DefaultColorMode))
	if cfg.Theme.DefaultColorMode == "" {
		cfg.Theme.DefaultColorMode = "system"
	}
	if !slices.Contains(model.AgentPortalValidColorModes, cfg.Theme.DefaultColorMode) {
		return model.AgentPortalConfig{}, common.NewMessage("Invalid default color mode")
	}

	cfg.Theme.Radius = strings.ToLower(strings.TrimSpace(cfg.Theme.Radius))
	if cfg.Theme.Radius == "" {
		cfg.Theme.Radius = "default"
	}
	if !slices.Contains(model.AgentPortalValidRadii, cfg.Theme.Radius) {
		return model.AgentPortalConfig{}, common.NewMessage("Invalid border radius setting")
	}

	// 2. Branding
	var err error
	cfg.Branding.FaviconURL, err = ValidateAgentHTTPSURL(cfg.Branding.FaviconURL, "Favicon URL must be a valid HTTPS URL")
	if err != nil {
		return model.AgentPortalConfig{}, err
	}
	cfg.Branding.DocsURL, err = ValidateAgentHTTPSURL(cfg.Branding.DocsURL, "Documentation URL must be a valid HTTPS URL")
	if err != nil {
		return model.AgentPortalConfig{}, err
	}
	cfg.Branding.SiteTitleSuffix, err = cleanAgentPlainText(cfg.Branding.SiteTitleSuffix, MaxAgentPortalTitleSuffixLen, "Site title suffix exceeds the maximum allowed length")
	if err != nil {
		return model.AgentPortalConfig{}, err
	}
	cfg.Branding.LoginHeadline, err = cleanAgentPlainText(cfg.Branding.LoginHeadline, MaxAgentPortalLoginHeadlineLen, "Login headline exceeds the maximum allowed length")
	if err != nil {
		return model.AgentPortalConfig{}, err
	}
	cfg.Branding.LoginSubtitle, err = cleanAgentPlainText(cfg.Branding.LoginSubtitle, MaxAgentPortalLoginSubtitleLen, "Login subtitle exceeds the maximum allowed length")
	if err != nil {
		return model.AgentPortalConfig{}, err
	}

	// 3. Content
	cfg.Content.HomeMode = strings.ToLower(strings.TrimSpace(cfg.Content.HomeMode))
	if cfg.Content.HomeMode == "" {
		cfg.Content.HomeMode = "default_branded"
	}
	if !slices.Contains(model.AgentPortalValidHomeModes, cfg.Content.HomeMode) {
		return model.AgentPortalConfig{}, common.NewMessage("Invalid home page mode")
	}
	cfg.Content.HeroBadge, err = cleanAgentPlainText(cfg.Content.HeroBadge, MaxAgentPortalHeroBadgeLen, "Hero badge exceeds the maximum allowed length")
	if err != nil {
		return model.AgentPortalConfig{}, err
	}
	cfg.Content.HeroTitle, err = cleanAgentPlainText(cfg.Content.HeroTitle, MaxAgentPortalHeroTitleLen, "Hero title exceeds the maximum allowed length")
	if err != nil {
		return model.AgentPortalConfig{}, err
	}
	cfg.Content.HeroSubtitle, err = cleanAgentPlainText(cfg.Content.HeroSubtitle, MaxAgentPortalHeroSubtitleLen, "Hero subtitle exceeds the maximum allowed length")
	if err != nil {
		return model.AgentPortalConfig{}, err
	}
	if len(cfg.Content.Highlights) > MaxAgentPortalHighlights {
		return model.AgentPortalConfig{}, common.NewMessage("At most 4 highlights are allowed")
	}
	cleanHighlights := make([]model.AgentPortalHighlight, 0, len(cfg.Content.Highlights))
	for _, h := range cfg.Content.Highlights {
		title, err := cleanAgentPlainText(h.Title, MaxAgentPortalHighlightTitleLen, "Highlight title exceeds the maximum allowed length")
		if err != nil {
			return model.AgentPortalConfig{}, err
		}
		desc, err := cleanAgentPlainText(h.Description, MaxAgentPortalHighlightDescLen, "Highlight description exceeds the maximum allowed length")
		if err != nil {
			return model.AgentPortalConfig{}, err
		}
		if title == "" || desc == "" {
			return model.AgentPortalConfig{}, common.NewMessage("Highlight title and description are required")
		}
		cleanHighlights = append(cleanHighlights, model.AgentPortalHighlight{
			Title:       title,
			Description: desc,
		})
	}
	cfg.Content.Highlights = cleanHighlights

	cfg.Content.NoticeMarkdown, err = sanitizeAgentMarkdownText(cfg.Content.NoticeMarkdown, MaxAgentPortalNoticeLen, "Notice content exceeds the maximum allowed length")
	if err != nil {
		return model.AgentPortalConfig{}, err
	}
	cfg.Content.AboutText, err = sanitizeAgentMarkdownText(cfg.Content.AboutText, MaxAgentPortalAboutLen, "About content exceeds the maximum allowed length")
	if err != nil {
		return model.AgentPortalConfig{}, err
	}

	// 4. Navigation
	cfg.Navigation.SidebarPreset = strings.ToLower(strings.TrimSpace(cfg.Navigation.SidebarPreset))
	if cfg.Navigation.SidebarPreset == "" {
		cfg.Navigation.SidebarPreset = "standard"
	}
	if !slices.Contains(model.AgentPortalValidSidebars, cfg.Navigation.SidebarPreset) {
		return model.AgentPortalConfig{}, common.NewMessage("Invalid sidebar preset")
	}
	if len(cfg.Navigation.HiddenSidebarModules) > len(model.AgentPortalOptionalModules) {
		return model.AgentPortalConfig{}, common.NewMessage("Invalid hidden sidebar module")
	}
	seenMods := make(map[string]struct{}, len(cfg.Navigation.HiddenSidebarModules))
	cleanMods := make([]string, 0, len(cfg.Navigation.HiddenSidebarModules))
	for _, rawMod := range cfg.Navigation.HiddenSidebarModules {
		mod := strings.ToLower(strings.TrimSpace(rawMod))
		if !slices.Contains(model.AgentPortalOptionalModules, mod) {
			return model.AgentPortalConfig{}, common.NewMessage("Invalid hidden sidebar module")
		}
		if _, exists := seenMods[mod]; !exists {
			seenMods[mod] = struct{}{}
			cleanMods = append(cleanMods, mod)
		}
	}
	slices.Sort(cleanMods)
	cfg.Navigation.HiddenSidebarModules = cleanMods

	// 5. API Guide
	cfg.APIGuide.PreferredScenario = strings.ToLower(strings.TrimSpace(cfg.APIGuide.PreferredScenario))
	if cfg.APIGuide.PreferredScenario == "" {
		cfg.APIGuide.PreferredScenario = "general"
	}
	if !slices.Contains(model.AgentPortalValidScenarios, cfg.APIGuide.PreferredScenario) {
		return model.AgentPortalConfig{}, common.NewMessage("Invalid API guide scenario")
	}
	cfg.APIGuide.EndpointLabel, err = cleanAgentPlainText(cfg.APIGuide.EndpointLabel, MaxAgentPortalEndpointLabelLen, "Endpoint label exceeds the maximum allowed length")
	if err != nil {
		return model.AgentPortalConfig{}, err
	}
	cfg.APIGuide.EndpointDescription, err = cleanAgentPlainText(cfg.APIGuide.EndpointDescription, MaxAgentPortalEndpointDescLen, "Endpoint description exceeds the maximum allowed length")
	if err != nil {
		return model.AgentPortalConfig{}, err
	}
	cfg.APIGuide.RecommendedModel = strings.TrimSpace(stripControlChars(cfg.APIGuide.RecommendedModel, false))
	if cfg.APIGuide.RecommendedModel != "" {
		if utf8.RuneCountInString(cfg.APIGuide.RecommendedModel) > MaxAgentPortalModelLen || !agentPortalModelRegex.MatchString(cfg.APIGuide.RecommendedModel) {
			return model.AgentPortalConfig{}, common.NewMessage("Invalid recommended model name")
		}
	}

	return cfg, nil
}

func containsControlChar(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func cleanAgentPlainText(raw string, maxRunes int, errKey string) (string, error) {
	cleaned := strings.TrimSpace(stripControlChars(raw, false))
	if utf8.RuneCountInString(cleaned) > maxRunes {
		return "", common.NewMessage(errKey)
	}
	return cleaned, nil
}

// sanitizeAgentMarkdownText trims control chars (preserving newlines/tabs),
// strips raw HTML tags and dangerous HTML subtrees while preserving Markdown
// syntax, and enforces the rune length limit.
func sanitizeAgentMarkdownText(raw string, maxRunes int, errKey string) (string, error) {
	cleaned := strings.ReplaceAll(raw, "\r\n", "\n")
	cleaned = strings.ReplaceAll(cleaned, "\r", "\n")
	cleaned = stripControlChars(cleaned, true)
	if utf8.RuneCountInString(strings.TrimSpace(cleaned)) > maxRunes {
		return "", common.NewMessage(errKey)
	}
	stripped := stripRawHTMLTags(cleaned)
	stripped = strings.TrimSpace(stripped)
	if utf8.RuneCountInString(stripped) > maxRunes {
		return "", common.NewMessage(errKey)
	}
	return stripped, nil
}

func stripRawHTMLTags(input string) string {
	if !strings.Contains(input, "<") {
		return input
	}
	z := html.NewTokenizer(strings.NewReader(input))
	var b strings.Builder
	b.Grow(len(input))
	dropDepth := 0
	var dropTag atom.Atom

	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			if z.Err() == io.EOF {
				return b.String()
			}
			return b.String()
		case html.TextToken:
			if dropDepth == 0 {
				b.Write(z.Raw())
			}
		case html.StartTagToken:
			name, _ := z.TagName()
			a := atom.Lookup(name)
			if dropDepth > 0 {
				if a == dropTag {
					dropDepth++
				}
				continue
			}
			if dropSubtreeTags[a] {
				dropDepth = 1
				dropTag = a
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			a := atom.Lookup(name)
			if dropDepth > 0 && a == dropTag {
				dropDepth--
				if dropDepth == 0 {
					dropTag = 0
				}
			}
		case html.SelfClosingTagToken, html.CommentToken, html.DoctypeToken:
			// Strip completely.
		}
	}
}
