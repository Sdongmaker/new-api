package controller

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/console_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAgentSubdomainLeakProtectionAll12Points(t *testing.T) {
	fx := setupAgentPhase2Fixture(t)

	// Configure rich primary platform settings that MUST NEVER leak onto agent subdomains.
	oldSystemName := common.SystemName
	oldLogo := common.Logo
	oldFooter := common.Footer
	oldWechatQR := common.WeChatAccountQRCodeImageURL
	oldGitHubClientId := common.GitHubClientId
	oldLinuxDOClientId := common.LinuxDOClientId
	oldTelegramBotName := common.TelegramBotName
	oldChats := setting.Chats
	oldDemoSite := operation_setting.DemoSiteEnabled
	oldConsole := *console_setting.GetConsoleSetting()
	oldGeneral := *operation_setting.GetGeneralSetting()
	oldLegal := *system_setting.GetLegalSettings()
	oldOIDC := *system_setting.GetOIDCSettings()
	oldDiscord := *system_setting.GetDiscordSettings()
	oldPasskey := system_setting.PasskeySettingsSnapshot()
	common.OptionMapRWMutex.Lock()
	if common.OptionMap == nil {
		common.OptionMap = make(map[string]string)
	}
	oldNotice := common.OptionMap["Notice"]
	oldAbout := common.OptionMap["About"]
	oldHome := common.OptionMap["HomePageContent"]
	oldHeaderNav := common.OptionMap["HeaderNavModules"]
	oldSidebarAdmin := common.OptionMap["SidebarModulesAdmin"]
	common.OptionMap["Notice"] = "PRIMARY SECRET NOTICE - recharge at new.28.al"
	common.OptionMap["About"] = "PRIMARY COMPANY ABOUT - support@primary.example"
	common.OptionMap["HomePageContent"] = "https://primary.example/landing-iframe"
	// Primary disables rankings and playground to prove agent cannot re-enable them.
	common.OptionMap["HeaderNavModules"] = `{"home":true,"console":true,"pricing":{"enabled":true,"requireAuth":true},"rankings":{"enabled":false,"requireAuth":false},"docs":true,"about":true}`
	common.OptionMap["SidebarModulesAdmin"] = `{"chat":{"enabled":true,"playground":false,"chat":true},"console":{"enabled":true,"detail":true,"token":true,"log":true,"audit":true,"midjourney":true,"task":true},"personal":{"enabled":true,"topup":true,"personal":true,"security":true}}`
	common.OptionMapRWMutex.Unlock()

	common.SystemName = "Primary Platform Corp"
	common.Logo = "https://new.28.al/primary-logo.png"
	common.Footer = "<div>Primary Platform Footer new.28.al</div>"
	common.WeChatAccountQRCodeImageURL = "https://new.28.al/wechat-qr.png"
	common.GitHubClientId = "gh-primary-client"
	common.LinuxDOClientId = "ld-primary-client"
	common.TelegramBotName = "primary_tg_bot"
	setting.Chats = []map[string]string{{"PrimaryChat": "https://chat.new.28.al"}}
	operation_setting.DemoSiteEnabled = true
	oidcCfg := system_setting.GetOIDCSettings()
	oidcCfg.Enabled = true
	oidcCfg.ClientId = "oidc-primary-id"
	oidcCfg.AuthorizationEndpoint = "https://sso.new.28.al/authorize"
	oidcCfg.DisplayName = "Primary SSO"
	discordCfg := system_setting.GetDiscordSettings()
	discordCfg.Enabled = true
	discordCfg.ClientId = "discord-primary-id"
	passkeyCfg := system_setting.GetPasskeySettings()
	passkeyCfg.Enabled = true
	passkeyCfg.RPDisplayName = "Primary Passkey"
	passkeyCfg.RPID = "new.28.al"
	cs := console_setting.GetConsoleSetting()
	cs.ApiInfoEnabled = true
	cs.ApiInfo = `[{"url":"https://new.28.al/v1","route":"Primary Route","description":"Main","color":"green"}]`
	cs.AnnouncementsEnabled = true
	cs.Announcements = `[{"content":"Primary Timeline Announcement","publishDate":"2026-01-01T00:00:00Z"}]`
	cs.FAQEnabled = true
	cs.FAQ = `[{"question":"Primary Q?","answer":"Primary A"}]`
	cs.UptimeKumaEnabled = true
	cs.UptimeKumaGroups = `[{"categoryName":"Core","url":"https://status.new.28.al","slug":"core"}]`
	operation_setting.GetGeneralSetting().DocsLink = "https://docs.new.28.al"
	legal := system_setting.GetLegalSettings()
	legal.UserAgreement = "Primary Corp User Agreement (new.28.al)"
	legal.PrivacyPolicy = "Primary Corp Privacy Policy (new.28.al)"

	t.Cleanup(func() {
		common.SystemName = oldSystemName
		common.Logo = oldLogo
		common.Footer = oldFooter
		common.WeChatAccountQRCodeImageURL = oldWechatQR
		common.GitHubClientId = oldGitHubClientId
		common.LinuxDOClientId = oldLinuxDOClientId
		common.TelegramBotName = oldTelegramBotName
		setting.Chats = oldChats
		operation_setting.DemoSiteEnabled = oldDemoSite
		*console_setting.GetConsoleSetting() = oldConsole
		*operation_setting.GetGeneralSetting() = oldGeneral
		*system_setting.GetLegalSettings() = oldLegal
		*system_setting.GetOIDCSettings() = oldOIDC
		*system_setting.GetDiscordSettings() = oldDiscord
		*system_setting.GetPasskeySettings() = oldPasskey
		common.OptionMapRWMutex.Lock()
		common.OptionMap["Notice"] = oldNotice
		common.OptionMap["About"] = oldAbout
		common.OptionMap["HomePageContent"] = oldHome
		common.OptionMap["HeaderNavModules"] = oldHeaderNav
		common.OptionMap["SidebarModulesAdmin"] = oldSidebarAdmin
		common.OptionMapRWMutex.Unlock()
	})

	// Leave agentA.FooterHTML, BrandName, and LogoURL empty on purpose to verify empty fallbacks never leak primary metadata.
	emptyStr := ""
	_, _, err := model.UpdateAgentTx(fx.agentA.ID, model.UpdateAgentParams{
		BrandName:  &emptyStr,
		LogoURL:    &emptyStr,
		FooterHTML: &emptyStr,
	})
	require.NoError(t, err)
	_ = service.InvalidateAgentDomainCache(t.Context())

	router := gin.New()
	router.Use(middleware.AgentDomainResolver())
	router.GET("/api/status", GetStatus)
	router.GET("/api/notice", GetNotice)
	router.GET("/api/about", GetAbout)
	router.GET("/api/home_page_content", GetHomePageContent)
	router.GET("/api/user-agreement", GetUserAgreement)
	router.GET("/api/privacy-policy", GetPrivacyPolicy)
	router.GET("/api/uptime/status", GetUptimeKumaStatus)

	// 1. Agent subdomain /api/status leak checks (default portal_config, empty footer_html).
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	req.Host = "alice.28.al"
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "Accept-Encoding, Host", rec.Header().Get("Vary"))

	var statusResp struct {
		Success bool           `json:"success"`
		Data    map[string]any `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &statusResp))
	require.True(t, statusResp.Success)
	d := statusResp.Data

	// Empty agent brand_name/logo_url/footer_html MUST NOT fall back to primary metadata!
	assert.Equal(t, fx.agentA.Name, d["system_name"])
	assert.Equal(t, "", d["logo"])
	assert.Equal(t, "", d["footer_html"])
	assert.Equal(t, false, d["demo_site_enabled"])
	assert.Equal(t, "", d["passkey_rp_id"])
	assert.Empty(t, d["passkey_rp_ids"])
	assert.Equal(t, "", d["passkey_display_name"])
	assert.Equal(t, "", d["oidc_client_id"])
	assert.Equal(t, "", d["oidc_authorization_endpoint"])
	assert.Equal(t, "", d["oidc_display_name"])
	assert.Equal(t, "", d["telegram_bot_name"])
	assert.Equal(t, false, d["telegram_oauth_configured"])
	assert.Equal(t, "", d["github_client_id"])
	assert.Equal(t, "", d["discord_client_id"])
	assert.Equal(t, "", d["linuxdo_client_id"])
	assert.Equal(t, "https://alice.28.al", d["server_address"])
	assert.Equal(t, false, d["announcements_enabled"])
	_, hasAnn := d["announcements"]
	assert.False(t, hasAnn)
	assert.Equal(t, false, d["faq_enabled"])
	_, hasFaq := d["faq"]
	assert.False(t, hasFaq)
	assert.Equal(t, false, d["uptime_kuma_enabled"])
	assert.Equal(t, "", d["docs_link"])
	assert.Equal(t, "", d["wechat_qrcode"])
	assert.Empty(t, d["chats"])
	assert.Equal(t, false, d["user_agreement_enabled"])
	assert.Equal(t, false, d["privacy_policy_enabled"])

	// api_info must only contain Alice's dedicated endpoint.
	apiInfo, ok := d["api_info"].([]any)
	require.True(t, ok)
	require.Len(t, apiInfo, 1)
	firstRoute, _ := apiInfo[0].(map[string]any)
	assert.Equal(t, "https://alice.28.al/v1", firstRoute["url"])
	assert.NotContains(t, rec.Body.String(), "new.28.al")

	// HeaderNavModules: docs hidden because docs_url is empty, rankings stays false, pricing keeps requireAuth=true.
	var navModules map[string]any
	require.NoError(t, common.UnmarshalJsonStr(d["HeaderNavModules"].(string), &navModules))
	assert.Equal(t, true, navModules["home"])
	assert.Equal(t, false, navModules["docs"])
	assert.Equal(t, false, navModules["about"])
	pricingNav := navModules["pricing"].(map[string]any)
	assert.Equal(t, true, pricingNav["enabled"])
	assert.Equal(t, true, pricingNav["requireAuth"])

	// agent_site.portal_config must omit notice_markdown and about_text.
	agentSite := d["agent_site"].(map[string]any)
	portalCfg := agentSite["portal_config"].(map[string]any)
	portalContent := portalCfg["content"].(map[string]any)
	_, hasNoticeInStatus := portalContent["notice_markdown"]
	_, hasAboutInStatus := portalContent["about_text"]
	assert.False(t, hasNoticeInStatus)
	assert.False(t, hasAboutInStatus)

	// 2. All 6 public endpoints on agent subdomain must return empty (no primary leakage) with Vary: Host.
	emptyEndpoints := []string{
		"/api/notice",
		"/api/about",
		"/api/home_page_content",
		"/api/user-agreement",
		"/api/privacy-policy",
	}
	for _, ep := range emptyEndpoints {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, ep, nil)
		r.Host = "alice.28.al"
		router.ServeHTTP(w, r)
		require.Equal(t, http.StatusOK, w.Code, ep)
		assert.Equal(t, "Accept-Encoding, Host", w.Header().Get("Vary"), ep)
		var resp struct {
			Success bool   `json:"success"`
			Data    string `json:"data"`
		}
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &resp), ep)
		assert.Equal(t, "", resp.Data, "endpoint %s must not leak primary content", ep)
	}

	// /api/uptime/status returns empty slice on agent subdomain.
	wUptime := httptest.NewRecorder()
	rUptime := httptest.NewRequest(http.MethodGet, "/api/uptime/status", nil)
	rUptime.Host = "alice.28.al"
	router.ServeHTTP(wUptime, rUptime)
	require.Equal(t, http.StatusOK, wUptime.Code)
	assert.Equal(t, "Accept-Encoding, Host", wUptime.Header().Get("Vary"))
	assert.Contains(t, wUptime.Body.String(), `"data":[]`)

	// 3. Configure custom portal_config (notice, about, docs_url, redirect_login, image_focus, rankings=true)
	// and verify intersection narrowing + agent notice/about serving.
	customPortal := model.AgentPortalConfig{
		Version: 1,
		Theme: model.AgentPortalThemeConfig{
			Preset:           "rose-garden",
			PrimaryColor:     "#e11d48",
			DefaultColorMode: "dark",
			Radius:           "lg",
		},
		Branding: model.AgentPortalBrandingConfig{
			FaviconURL:      "https://cdn.alice.example/favicon.ico",
			SiteTitleSuffix: "Image Studio",
			DocsURL:         "https://docs.alice.example/guide",
		},
		Content: model.AgentPortalContentConfig{
			HomeMode:       "redirect_login",
			NoticeMarkdown: "## Welcome to Alice Studio",
			AboutText:      "Contact Alice support.",
		},
		Navigation: model.AgentPortalNavConfig{
			ShowHome:             model.BoolPtr(true), // forced false by redirect_login
			ShowPricing:          model.BoolPtr(true),
			ShowRankings:         model.BoolPtr(true), // forced false because primary disabled rankings!
			ShowDocs:             model.BoolPtr(true),
			ShowAbout:            model.BoolPtr(true),
			SidebarPreset:        "image_focus",     // hides chat
			HiddenSidebarModules: []string{"audit"}, // also hides audit
		},
		APIGuide: model.AgentPortalAPIGuideConfig{
			PreferredScenario:   "image",
			EndpointLabel:       "Alice Fast Image Route",
			EndpointDescription: "Optimized for Flux and GPT Image",
			RecommendedModel:    "gpt-image-1",
		},
	}
	_, _, err = model.UpdateAgentTx(fx.agentA.ID, model.UpdateAgentParams{PortalConfig: &customPortal})
	require.NoError(t, err)
	_ = service.InvalidateAgentDomainCache(t.Context())

	// Verify /api/notice and /api/about return agent content.
	wNotice := httptest.NewRecorder()
	rNotice := httptest.NewRequest(http.MethodGet, "/api/notice", nil)
	rNotice.Host = "alice.28.al"
	router.ServeHTTP(wNotice, rNotice)
	assert.Contains(t, wNotice.Body.String(), "Welcome to Alice Studio")

	wAbout := httptest.NewRecorder()
	rAbout := httptest.NewRequest(http.MethodGet, "/api/about", nil)
	rAbout.Host = "alice.28.al"
	router.ServeHTTP(wAbout, rAbout)
	assert.Contains(t, wAbout.Body.String(), "Contact Alice support.")

	// Verify /api/status reflects monotonic narrowing (primary ∩ agent).
	wStatus2 := httptest.NewRecorder()
	rStatus2 := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	rStatus2.Host = "alice.28.al"
	router.ServeHTTP(wStatus2, rStatus2)
	require.NoError(t, common.Unmarshal(wStatus2.Body.Bytes(), &statusResp))
	d2 := statusResp.Data
	assert.Equal(t, "https://docs.alice.example/guide", d2["docs_link"])

	require.NoError(t, common.UnmarshalJsonStr(d2["HeaderNavModules"].(string), &navModules))
	assert.Equal(t, false, navModules["home"], "redirect_login forces header home=false")
	assert.Equal(t, true, navModules["docs"], "docs_url enables docs link")
	assert.Equal(t, true, navModules["about"])
	rankingsNav := navModules["rankings"].(map[string]any)
	assert.Equal(t, false, rankingsNav["enabled"], "agent cannot re-enable primary-disabled rankings")

	var sidebar map[string]map[string]bool
	require.NoError(t, common.UnmarshalJsonStr(d2["SidebarModulesAdmin"].(string), &sidebar))
	assert.False(t, sidebar["chat"]["playground"], "primary-disabled playground stays false")
	assert.False(t, sidebar["chat"]["chat"], "image_focus hides chat")
	assert.False(t, sidebar["chat"]["enabled"], "chat group disabled when both children are hidden")
	assert.False(t, sidebar["console"]["audit"], "hidden_sidebar_modules hides audit")
	assert.True(t, sidebar["console"]["midjourney"], "image_focus keeps drawing logs visible")
	assert.True(t, sidebar["console"]["task"], "image_focus keeps task logs visible")
	assert.True(t, sidebar["console"]["detail"], "core overview stays locked enabled")
	assert.True(t, sidebar["console"]["token"], "core api keys stays locked enabled")
	assert.True(t, sidebar["console"]["log"], "core logs stays locked enabled")
	assert.True(t, sidebar["personal"]["topup"], "core wallet stays locked enabled")

	// 4. Primary domain requests remain completely unaffected and carry symmetric Vary: Host!
	wPrimary := httptest.NewRecorder()
	rPrimary := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	rPrimary.Host = "new.28.al"
	router.ServeHTTP(wPrimary, rPrimary)
	require.Equal(t, http.StatusOK, wPrimary.Code)
	assert.Contains(t, wPrimary.Header().Get("Vary"), "Host")
	assert.Contains(t, wPrimary.Body.String(), "Primary Platform Footer")
	assert.Contains(t, wPrimary.Body.String(), "docs.new.28.al")

	wPrimaryNotice := httptest.NewRecorder()
	rPrimaryNotice := httptest.NewRequest(http.MethodGet, "/api/notice", nil)
	rPrimaryNotice.Host = "new.28.al"
	router.ServeHTTP(wPrimaryNotice, rPrimaryNotice)
	assert.Equal(t, "Accept-Encoding, Host", wPrimaryNotice.Header().Get("Vary"))
	assert.Contains(t, wPrimaryNotice.Body.String(), "PRIMARY SECRET NOTICE")

	wPrimaryLegal := httptest.NewRecorder()
	rPrimaryLegal := httptest.NewRequest(http.MethodGet, "/api/user-agreement", nil)
	rPrimaryLegal.Host = "new.28.al"
	router.ServeHTTP(wPrimaryLegal, rPrimaryLegal)
	assert.Equal(t, "Accept-Encoding, Host", wPrimaryLegal.Header().Get("Vary"))
	assert.Contains(t, wPrimaryLegal.Body.String(), "Primary Corp User Agreement")
}

func TestAgentHeaderNavModuleAuthBackendEnforcement(t *testing.T) {
	fx := setupAgentPhase2Fixture(t)

	common.OptionMapRWMutex.Lock()
	if common.OptionMap == nil {
		common.OptionMap = make(map[string]string)
	}
	oldHeaderNav := common.OptionMap["HeaderNavModules"]
	// Primary allows both rankings and pricing publicly.
	common.OptionMap["HeaderNavModules"] = `{"home":true,"console":true,"pricing":{"enabled":true,"requireAuth":false},"rankings":{"enabled":true,"requireAuth":false},"docs":true,"about":true}`
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap["HeaderNavModules"] = oldHeaderNav
		common.OptionMapRWMutex.Unlock()
	})

	// Agent disables both rankings (default false) and pricing (explicit false).
	portal := model.DefaultAgentPortalConfig()
	portal.Navigation.ShowRankings = model.BoolPtr(false)
	portal.Navigation.ShowPricing = model.BoolPtr(false)
	_, _, err := model.UpdateAgentTx(fx.agentA.ID, model.UpdateAgentParams{PortalConfig: &portal})
	require.NoError(t, err)
	_ = service.InvalidateAgentDomainCache(t.Context())

	router := gin.New()
	router.Use(middleware.AgentDomainResolver())
	router.GET("/api/rankings", middleware.HeaderNavModuleAuth("rankings"), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"success": true})
	})
	router.GET("/api/pricing", middleware.HeaderNavModuleAuth("pricing"), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"success": true})
	})

	// Agent subdomain must return 403 for both rankings and pricing.
	for _, ep := range []string{"/api/rankings", "/api/pricing"} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, ep, nil)
		req.Host = "alice.28.al"
		router.ServeHTTP(w, req)
		assert.Equal(t, http.StatusForbidden, w.Code, "agent subdomain %s must be blocked", ep)
	}

	// Primary domain continues returning 200 for both.
	for _, ep := range []string{"/api/rankings", "/api/pricing"} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, ep, nil)
		req.Host = "new.28.al"
		router.ServeHTTP(w, req)
		assert.Equal(t, http.StatusOK, w.Code, "primary domain %s must remain enabled", ep)
	}
}

func TestAgentPortalConfigValidationSanitizationAndReset(t *testing.T) {
	fx := setupAgentPhase2Fixture(t)

	// Table-driven validation rejection cases.
	badPayloads := []struct {
		name string
		body string
	}{
		{"invalid_hex_word", `{"portal_config":{"theme":{"primary_color":"red"}}}`},
		{"invalid_hex_short", `{"portal_config":{"theme":{"primary_color":"#fff"}}}`},
		{"invalid_hex_css_inject", `{"portal_config":{"theme":{"primary_color":"#ff0000;background:url(x)"}}}`},
		{"invalid_preset", `{"portal_config":{"theme":{"preset":"neon-hack"}}}`},
		{"invalid_color_mode", `{"portal_config":{"theme":{"default_color_mode":"sepia"}}}`},
		{"invalid_radius", `{"portal_config":{"theme":{"radius":"99px"}}}`},
		{"http_favicon", `{"portal_config":{"branding":{"favicon_url":"http://example.com/a.ico"}}}`},
		{"js_docs_url", `{"portal_config":{"branding":{"docs_url":"javascript:alert(1)"}}}`},
		{"userinfo_url", `{"portal_config":{"branding":{"docs_url":"https://user:pass@example.com/docs"}}}`},
		{"loopback_ip_url", `{"portal_config":{"branding":{"favicon_url":"https://127.0.0.1/fav.ico"}}}`},
		{"private_ip_url", `{"portal_config":{"branding":{"favicon_url":"https://10.0.0.5/fav.ico"}}}`},
		{"metadata_ip_url", `{"portal_config":{"branding":{"docs_url":"https://169.254.169.254/latest/meta-data"}}}`},
		{"ipv6_loopback_url", `{"portal_config":{"branding":{"favicon_url":"https://[::1]/fav.ico"}}}`},
		{"localhost_url", `{"portal_config":{"branding":{"docs_url":"https://localhost/docs"}}}`},
		{"google_internal_url", `{"portal_config":{"branding":{"docs_url":"https://metadata.google.internal/computeMetadata/v1/"}}}`},
		{"docker_internal_url", `{"portal_config":{"branding":{"favicon_url":"https://host.docker.internal/secret"}}}`},
		{"localdomain_url", `{"portal_config":{"branding":{"docs_url":"https://db.localdomain/docs"}}}`},
		{"home_arpa_url", `{"portal_config":{"branding":{"docs_url":"https://router.home.arpa/docs"}}}`},
		{"short_ipv4_127_1", `{"portal_config":{"branding":{"docs_url":"https://127.1/secret"}}}`},
		{"octal_ipv4", `{"portal_config":{"branding":{"docs_url":"https://0177.0.0.1/secret"}}}`},
		{"hex_ipv4", `{"portal_config":{"branding":{"docs_url":"https://0x7f.0.0.1/secret"}}}`},
		{"short_metadata_ipv4", `{"portal_config":{"branding":{"docs_url":"https://169.254.43518/latest/meta-data"}}}`},
		{"ipv6_zone_id_url", `{"portal_config":{"branding":{"docs_url":"https://[fe80::1%25en0.1]/secret"}}}`},
		{"malformed_double_dot_host", `{"portal_config":{"branding":{"docs_url":"https://..example.com/a"}}}`},
		{"malformed_leading_dot_host", `{"portal_config":{"branding":{"docs_url":"https://.com/a"}}}`},
		{"bare_internal_host", `{"portal_config":{"branding":{"docs_url":"https://redis/info"}}}`},
		{"control_char_url", `{"portal_config":{"branding":{"docs_url":"https://example.com/a\r\nb"}}}`},
		{"too_long_url", `{"portal_config":{"branding":{"docs_url":"https://example.com/` + strings.Repeat("a", 510) + `"}}}`},
		{"private_logo_url", `{"logo_url":"https://192.168.1.1/logo.png"}`},
		{"invalid_home_mode", `{"portal_config":{"content":{"home_mode":"custom_iframe"}}}`},
		{"too_many_highlights", `{"portal_config":{"content":{"highlights":[{"title":"1","description":"d"},{"title":"2","description":"d"},{"title":"3","description":"d"},{"title":"4","description":"d"},{"title":"5","description":"d"}]}}}`},
		{"empty_highlight_title", `{"portal_config":{"content":{"highlights":[{"title":"  ","description":"desc"}]}}}`},
		{"invalid_sidebar_preset", `{"portal_config":{"navigation":{"sidebar_preset":"god_mode"}}}`},
		{"forbid_hiding_core_token", `{"portal_config":{"navigation":{"hidden_sidebar_modules":["token"]}}}`},
		{"forbid_hiding_core_wallet", `{"portal_config":{"navigation":{"hidden_sidebar_modules":["topup"]}}}`},
		{"invalid_scenario", `{"portal_config":{"api_guide":{"preferred_scenario":"crypto"}}}`},
		{"invalid_model_chars", `{"portal_config":{"api_guide":{"recommended_model":"gpt-4; rm -rf /"}}}`},
	}

	router := gin.New()
	agentGroup := router.Group("/api/agent", func(c *gin.Context) {
		c.Set("id", fx.agentAUser.Id)
		c.Set("username", fx.agentAUser.Username)
		c.Set("role", fx.agentAUser.Role)
		c.Next()
	}, middleware.AgentAuth(false))
	agentGroup.GET("/site-config", AgentGetSiteConfig)
	agentGroup.PUT("/site-config", AgentUpdateSiteConfig)

	adminGroup := router.Group("/api/admin/agents", func(c *gin.Context) {
		c.Set("id", fx.rootUser.Id)
		c.Set("username", fx.rootUser.Username)
		c.Set("role", fx.rootUser.Role)
		c.Next()
	})
	adminGroup.PUT("/:id", AdminUpdateAgent)

	for _, tc := range badPayloads {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPut, "/api/agent/site-config", bytes.NewBufferString(tc.body))
			req.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(w, req)
			assert.Equal(t, http.StatusBadRequest, w.Code, "payload %s should be rejected: %s", tc.name, w.Body.String())
		})
	}

	// Valid update with uppercase hex + XSS payload in notice_markdown/about_text: HTML must be stripped!
	validBody := `{
		"brand_name": "Alice Creative Studio",
		"logo_url": "https://cdn.alice.example/logo.png",
		"portal_config": {
			"version": 1,
			"theme": {
				"preset": "lavender-dream",
				"primary_color": "#7C3AED",
				"default_color_mode": "dark",
				"radius": "lg"
			},
			"branding": {
				"favicon_url": "https://cdn.alice.example/fav.png",
				"site_title_suffix": "AI Image Hub",
				"login_headline": "Welcome Creators",
				"login_subtitle": "Fast image API",
				"docs_url": "https://docs.alice.example/start"
			},
			"content": {
				"home_mode": "structured",
				"hero_badge": "Fast Image",
				"hero_title": "Create Stunning Visuals",
				"hero_subtitle": "Pay-as-you-go API",
				"highlights": [{"title": "Fast", "description": "Sub-second routing"}],
				"notice_markdown": "## Notice\n<script>alert(1)</script><style>body{display:none}</style><svg onload=alert(2)></svg><img src=x onerror=alert(3)><<!---->script>alert(4)<<!---->/script><<!---->img src=x onerror=alert(5)><<x>iframe src=https://evil.example><</x>/iframe>Hello **World** ` + "`" + `Array<string>` + "`" + ` [Docs](https://docs.alice.example)",
				"about_text": "We build tools.<iframe src='https://evil.example'></iframe>\n` + "```" + `ts\nconst list: Array<string> = []\n` + "```" + `\n**Reliable**"
			},
			"navigation": {
				"show_home": true,
				"show_pricing": true,
				"show_rankings": false,
				"show_docs": true,
				"show_about": true,
				"sidebar_preset": "image_focus",
				"hidden_sidebar_modules": ["task", "audit", "task"]
			},
			"api_guide": {
				"preferred_scenario": "image",
				"endpoint_label": "Alice Image Route",
				"endpoint_description": "For ComfyUI",
				"recommended_model": "gpt-image-1"
			}
		}
	}`
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/agent/site-config", bytes.NewBufferString(validBody))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var saveResp struct {
		Success bool `json:"success"`
		Data    struct {
			BrandName    string                  `json:"brand_name"`
			PortalConfig model.AgentPortalConfig `json:"portal_config"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &saveResp))
	require.True(t, saveResp.Success)
	assert.Equal(t, "#7c3aed", saveResp.Data.PortalConfig.Theme.PrimaryColor)
	assert.Equal(t, []string{"audit", "task"}, saveResp.Data.PortalConfig.Navigation.HiddenSidebarModules)
	assert.NotContains(t, saveResp.Data.PortalConfig.Content.NoticeMarkdown, "<script")
	assert.NotContains(t, saveResp.Data.PortalConfig.Content.NoticeMarkdown, "<style")
	assert.NotContains(t, saveResp.Data.PortalConfig.Content.NoticeMarkdown, "<svg")
	assert.NotContains(t, saveResp.Data.PortalConfig.Content.NoticeMarkdown, "<img")
	assert.NotContains(t, saveResp.Data.PortalConfig.Content.NoticeMarkdown, "<iframe")
	assert.Contains(t, saveResp.Data.PortalConfig.Content.NoticeMarkdown, "Hello **World**")
	assert.Contains(t, saveResp.Data.PortalConfig.Content.NoticeMarkdown, "`Array<string>`")
	assert.NotContains(t, saveResp.Data.PortalConfig.Content.AboutText, "<iframe")
	assert.Contains(t, saveResp.Data.PortalConfig.Content.AboutText, "Array<string>")
	assert.Contains(t, saveResp.Data.PortalConfig.Content.AboutText, "**Reliable**")

	// Agent reset_portal_config preserves brand_name & logo_url while resetting portal_config.
	wReset := httptest.NewRecorder()
	rReset := httptest.NewRequest(http.MethodPut, "/api/agent/site-config", bytes.NewBufferString(`{"reset_portal_config":true}`))
	rReset.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(wReset, rReset)
	require.Equal(t, http.StatusOK, wReset.Code)
	require.NoError(t, common.Unmarshal(wReset.Body.Bytes(), &saveResp))
	assert.Equal(t, "Alice Creative Studio", saveResp.Data.BrandName, "reset must preserve brand_name")
	assert.Equal(t, "default", saveResp.Data.PortalConfig.Theme.Preset)
	assert.Equal(t, "", saveResp.Data.PortalConfig.Theme.PrimaryColor)
	assert.Equal(t, "default_branded", saveResp.Data.PortalConfig.Content.HomeMode)

	// Re-apply custom portal_config, then verify Root admin force reset via PUT /api/admin/agents/:id.
	wReapply := httptest.NewRecorder()
	rReapply := httptest.NewRequest(http.MethodPut, "/api/agent/site-config", bytes.NewBufferString(validBody))
	rReapply.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(wReapply, rReapply)
	require.Equal(t, http.StatusOK, wReapply.Code)

	wAdmin := httptest.NewRecorder()
	rAdmin := httptest.NewRequest(http.MethodPut, "/api/admin/agents/1", bytes.NewBufferString(`{"reset_portal_config":true}`))
	rAdmin.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(wAdmin, rAdmin)
	require.Equal(t, http.StatusOK, wAdmin.Code, wAdmin.Body.String())

	reloaded, err := model.GetAgentByID(fx.agentA.ID)
	require.NoError(t, err)
	assert.Equal(t, "Alice Creative Studio", reloaded.BrandName)
	assert.Equal(t, "default", model.AgentPortalConfig(reloaded.PortalConfig).Theme.Preset)
	assert.Equal(t, "", model.AgentPortalConfig(reloaded.PortalConfig).Content.NoticeMarkdown)

	// Verify audit logs captured both before and after portal_config diffs.
	logs, total, err := model.ListAgentAuditLogs(model.AgentAuditFilter{AgentID: fx.agentA.ID}, 0, 20)
	require.NoError(t, err)
	require.GreaterOrEqual(t, total, int64(3))
	foundAdminReset := false
	for _, entry := range logs {
		if entry.Action == "agent.update" && entry.ActorRole == "root" {
			foundAdminReset = true
			assert.Contains(t, string(entry.BeforeJSON), "lavender-dream")
			assert.Contains(t, string(entry.AfterJSON), `"preset":"default"`)
		}
	}
	assert.True(t, foundAdminReset, "admin reset_portal_config must be recorded in agent_audit_logs with before/after diff")
}

func TestAgentHTTPSURLValidationDistinguishesPrivateAddressFromProtocol(t *testing.T) {
	protocolErr := "Logo URL must be a valid HTTPS URL"
	privateErr := "URL cannot point to a private, local, or internal network address"

	// Non-HTTPS protocol error preserves field-specific HTTPS error message.
	_, err := service.ValidateAgentHTTPSURL("http://cdn.example.com/logo.png", protocolErr)
	require.Error(t, err)
	assert.Equal(t, protocolErr, err.Error())

	// Private/loopback/internal hosts return distinct private-address error message.
	for _, raw := range []string{
		"https://127.0.0.1/logo.png",
		"https://localhost/logo.png",
		"https://10.0.0.1/logo.png",
		"https://192.168.1.5/logo.png",
		"https://[::1]/logo.png",
		"https://service.internal/logo.png",
		"https://printer.local/logo.png",
	} {
		_, err := service.ValidateAgentHTTPSURL(raw, protocolErr)
		require.Error(t, err, "url=%s", raw)
		assert.Equal(t, privateErr, err.Error(), "url=%s", raw)
	}

	// Valid public HTTPS URL passes cleanly.
	cleaned, err := service.ValidateAgentHTTPSURL("https://cdn.example.com/logo.png", protocolErr)
	require.NoError(t, err)
	assert.Equal(t, "https://cdn.example.com/logo.png", cleaned)
}
