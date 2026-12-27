package service

import (
	"io"
	"net/netip"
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
	maxHTMLStripIterations          = 10
)

var (
	agentPortalHexColorRegex = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	agentPortalModelRegex    = regexp.MustCompile(`^[a-zA-Z0-9._:/-]+$`)
	agentDNSLabelRegex       = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	agentAlphaTLDRegex       = regexp.MustCompile(`^[a-z]{2,63}$`)
	agentPunycodeTLDRegex    = regexp.MustCompile(`^xn--[a-z0-9][a-z0-9-]{0,57}[a-z0-9]$`)

	blockedInternalHostSuffixes = []string{
		".localhost",
		".local",
		".internal",
		".localdomain",
		".home.arpa",
	}

	agentPrivateIPv4Prefixes = mustParsePrefixes([]string{
		"0.0.0.0/8",
		"10.0.0.0/8",
		"100.64.0.0/10",
		"127.0.0.0/8",
		"169.254.0.0/16",
		"172.16.0.0/12",
		"192.0.0.0/24",
		"192.0.2.0/24",
		"192.168.0.0/16",
		"198.18.0.0/15",
		"198.51.100.0/24",
		"203.0.113.0/24",
		"224.0.0.0/4",
		"240.0.0.0/4",
		"255.255.255.255/32",
	})

	agentPrivateIPv6Prefixes = mustParsePrefixes([]string{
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
	})
)

func mustParsePrefixes(cidrs []string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(cidrs))
	for _, c := range cidrs {
		if p, err := netip.ParsePrefix(c); err == nil {
			out = append(out, p)
		}
	}
	return out
}

func isPrivateOrReservedAgentAddr(addr netip.Addr) bool {
	if !addr.IsValid() || addr.Zone() != "" {
		return true
	}
	unmapped := addr.Unmap()
	if unmapped.IsUnspecified() ||
		unmapped.IsLoopback() ||
		unmapped.IsPrivate() ||
		unmapped.IsLinkLocalUnicast() ||
		unmapped.IsLinkLocalMulticast() ||
		unmapped.IsInterfaceLocalMulticast() ||
		unmapped.IsMulticast() {
		return true
	}
	if unmapped.Is4() {
		for _, p := range agentPrivateIPv4Prefixes {
			if p.Contains(unmapped) {
				return true
			}
		}
		return false
	}
	for _, p := range agentPrivateIPv6Prefixes {
		if p.Contains(unmapped) {
			return true
		}
	}
	return false
}

func isValidPublicDNSHostname(host string) bool {
	if len(host) == 0 || len(host) > 253 {
		return false
	}
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if !agentDNSLabelRegex.MatchString(label) {
			return false
		}
	}
	tld := labels[len(labels)-1]
	return agentAlphaTLDRegex.MatchString(tld) || agentPunycodeTLDRegex.MatchString(tld)
}

// ValidateAgentHTTPSURL validates an optional agent portal URL (logo_url, favicon_url, docs_url).
// Empty strings are allowed. Non-empty URLs must use https://, have a valid public host,
// contain no userinfo, zone IDs, or control characters, not exceed 512 runes, and not target
// localhost, internal TLDs, or private/loopback/reserved/non-canonical IP literals.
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
	rawHostname := u.Hostname()
	if strings.Contains(rawHostname, "%") {
		return "", common.NewMessage("URL cannot point to a private, local, or internal network address")
	}
	if strings.Contains(u.Host, "%") {
		return "", common.NewMessage(errMsgKey)
	}
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(rawHostname), "."))
	if host == "" {
		return "", common.NewMessage(errMsgKey)
	}
	if host == "localhost" {
		return "", common.NewMessage("URL cannot point to a private, local, or internal network address")
	}
	for _, suffix := range blockedInternalHostSuffixes {
		if strings.HasSuffix(host, suffix) {
			return "", common.NewMessage("URL cannot point to a private, local, or internal network address")
		}
	}
	if portStr := u.Port(); portStr != "" {
		port, err := strconv.Atoi(portStr)
		if err != nil || port < 1 || port > 65535 {
			return "", common.NewMessage(errMsgKey)
		}
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if isPrivateOrReservedAgentAddr(addr) {
			return "", common.NewMessage("URL cannot point to a private, local, or internal network address")
		}
		return cleaned, nil
	}
	// Non-IP hostnames must be strict RFC 1123 public DNS names with a non-numeric TLD.
	// This also blocks shortened/octal/hex IPv4 literals (127.1, 0177.0.0.1, 0x7f.0.0.1, 169.254.43518).
	if !isValidPublicDNSHostname(host) {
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
// strips raw HTML tags and dangerous HTML subtrees outside Markdown code spans
// using a fixed-point loop + residual tag guard, and enforces the rune length limit.
func sanitizeAgentMarkdownText(raw string, maxRunes int, errKey string) (string, error) {
	cleaned := strings.ReplaceAll(raw, "\r\n", "\n")
	cleaned = strings.ReplaceAll(cleaned, "\r", "\n")
	cleaned = stripControlChars(cleaned, true)
	if utf8.RuneCountInString(strings.TrimSpace(cleaned)) > maxRunes {
		return "", common.NewMessage(errKey)
	}
	stripped := stripRawHTMLOutsideCode(cleaned)
	stripped = strings.TrimSpace(stripped)
	if utf8.RuneCountInString(stripped) > maxRunes {
		return "", common.NewMessage(errKey)
	}
	return stripped, nil
}

// stripRawHTMLOutsideCode preserves Markdown fenced code blocks and inline
// backtick code spans (e.g. `Array<string>`) while stripping raw HTML in all
// prose segments to a fixed point.
func stripRawHTMLOutsideCode(input string) string {
	if !strings.Contains(input, "<") {
		return input
	}
	var out strings.Builder
	out.Grow(len(input))

	lines := strings.Split(input, "\n")
	var proseBuf strings.Builder
	flushProse := func() {
		if proseBuf.Len() == 0 {
			return
		}
		out.WriteString(stripRawHTMLInInlineMarkdown(proseBuf.String()))
		proseBuf.Reset()
	}

	inFence := false
	fenceChar := byte(0)
	fenceLen := 0

	for i, line := range lines {
		if !inFence {
			if fc, fl, ok := parseFenceOpener(line); ok {
				flushProse()
				inFence = true
				fenceChar = fc
				fenceLen = fl
				out.WriteString(line)
				if i < len(lines)-1 {
					out.WriteByte('\n')
				}
				continue
			}
			proseBuf.WriteString(line)
			if i < len(lines)-1 {
				proseBuf.WriteByte('\n')
			}
		} else {
			out.WriteString(line)
			if i < len(lines)-1 {
				out.WriteByte('\n')
			}
			if isFenceCloser(line, fenceChar, fenceLen) {
				inFence = false
				fenceChar = 0
				fenceLen = 0
			}
		}
	}
	flushProse()
	return out.String()
}

func parseFenceOpener(line string) (byte, int, bool) {
	trimmed := strings.TrimLeft(line, " ")
	if len(line)-len(trimmed) > 3 || len(trimmed) < 3 {
		return 0, 0, false
	}
	ch := trimmed[0]
	if ch != '`' && ch != '~' {
		return 0, 0, false
	}
	n := 0
	for n < len(trimmed) && trimmed[n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0, false
	}
	info := trimmed[n:]
	if ch == '`' && strings.ContainsRune(info, '`') {
		return 0, 0, false
	}
	return ch, n, true
}

func isFenceCloser(line string, ch byte, minLen int) bool {
	trimmed := strings.TrimLeft(line, " ")
	if len(line)-len(trimmed) > 3 {
		return false
	}
	n := 0
	for n < len(trimmed) && trimmed[n] == ch {
		n++
	}
	if n < minLen {
		return false
	}
	return strings.TrimSpace(trimmed[n:]) == ""
}

func stripRawHTMLInInlineMarkdown(input string) string {
	if !strings.Contains(input, "<") {
		return input
	}
	if !strings.Contains(input, "`") {
		return stripRawHTMLProse(input)
	}
	var out strings.Builder
	out.Grow(len(input))
	var prose strings.Builder
	flush := func() {
		if prose.Len() == 0 {
			return
		}
		out.WriteString(stripRawHTMLProse(prose.String()))
		prose.Reset()
	}

	i := 0
	for i < len(input) {
		if input[i] == '`' {
			start := i
			for i < len(input) && input[i] == '`' {
				i++
			}
			tickLen := i - start
			delim := input[start:i]
			// Find exact matching closing backtick run of the same length.
			closeIdx := findClosingBackticks(input, i, tickLen)
			if closeIdx >= 0 {
				flush()
				out.WriteString(input[start : closeIdx+tickLen])
				i = closeIdx + tickLen
				continue
			}
			prose.WriteString(delim)
			continue
		}
		prose.WriteByte(input[i])
		i++
	}
	flush()
	return out.String()
}

func findClosingBackticks(s string, from int, tickLen int) int {
	for i := from; i < len(s); {
		if s[i] == '`' {
			start := i
			for i < len(s) && s[i] == '`' {
				i++
			}
			if i-start == tickLen {
				return start
			}
			continue
		}
		i++
	}
	return -1
}

// stripRawHTMLProse iteratively strips raw HTML tags/comments/subtrees until a
// fixed point is reached, then neutralizes any remaining tag-like '<' sequences
// so nested/comment-split reconstruction bypasses can never survive.
func stripRawHTMLProse(input string) string {
	if !strings.Contains(input, "<") {
		return input
	}
	cur := input
	converged := false
	for range maxHTMLStripIterations {
		next := stripRawHTMLTagsOnce(cur)
		if next == cur {
			converged = true
			break
		}
		cur = next
		if !strings.Contains(cur, "<") {
			return cur
		}
	}
	if !converged {
		cur = strings.ReplaceAll(cur, "<", "&lt;")
		cur = strings.ReplaceAll(cur, ">", "&gt;")
		return cur
	}
	return escapeResidualHTMLTagStarts(cur)
}

func escapeResidualHTMLTagStarts(input string) string {
	if !strings.Contains(input, "<") {
		return input
	}
	var b strings.Builder
	b.Grow(len(input))
	for i := 0; i < len(input); i++ {
		if input[i] == '<' && i+1 < len(input) {
			next := input[i+1]
			if (next >= 'a' && next <= 'z') || (next >= 'A' && next <= 'Z') || next == '/' || next == '!' || next == '?' {
				b.WriteString("&lt;")
				continue
			}
		}
		b.WriteByte(input[i])
	}
	return b.String()
}

func stripRawHTMLTagsOnce(input string) string {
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
