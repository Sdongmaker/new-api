package controller

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type mockOAuthProfile struct {
	Sub            string
	Name           string
	Email          string
	EmailVerified  *bool
	IDToken        string
	FailSecondInfo bool
}

type mockGoogleOAuthServer struct {
	server *httptest.Server

	mu            sync.Mutex
	profiles      map[string]mockOAuthProfile // code -> profile
	challenges    map[string]string           // code -> expected PKCE S256 challenge
	tokens        map[string]mockOAuthProfile // access_token -> profile
	userInfoCalls map[string]int              // access_token -> call count
	lastReq       struct {
		RedirectURI  string
		CodeVerifier string
		ClientID     string
		ClientSecret string
	}
}

func newMockGoogleOAuthServer(t *testing.T) *mockGoogleOAuthServer {
	t.Helper()
	m := &mockGoogleOAuthServer{
		profiles:      make(map[string]mockOAuthProfile),
		challenges:    make(map[string]string),
		tokens:        make(map[string]mockOAuthProfile),
		userInfoCalls: make(map[string]int),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		_ = r.ParseForm()
		code := r.FormValue("code")
		verifier := r.FormValue("code_verifier")
		redirectURI := r.FormValue("redirect_uri")

		m.mu.Lock()
		m.lastReq.RedirectURI = redirectURI
		m.lastReq.CodeVerifier = verifier
		m.lastReq.ClientID = r.FormValue("client_id")
		m.lastReq.ClientSecret = r.FormValue("client_secret")
		profile, ok := m.profiles[code]
		expectedChallenge := m.challenges[code]
		m.mu.Unlock()

		if !ok {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"unknown code"}`))
			return
		}
		if expectedChallenge != "" {
			sum := sha256.Sum256([]byte(verifier))
			gotChallenge := base64.RawURLEncoding.EncodeToString(sum[:])
			if gotChallenge != expectedChallenge {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"pkce verifier mismatch"}`))
				return
			}
		}

		accessToken := "tok_" + code
		m.mu.Lock()
		m.tokens[accessToken] = profile
		m.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		tokenPayload := map[string]any{
			"access_token": accessToken,
			"token_type":   "Bearer",
			"expires_in":   3600,
			"scope":        "openid email profile",
		}
		if profile.IDToken != "" {
			tokenPayload["id_token"] = profile.IDToken
		}
		resp, _ := common.Marshal(tokenPayload)
		_, _ = w.Write(resp)
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		authz := r.Header.Get("Authorization")
		token := strings.TrimSpace(strings.TrimPrefix(authz, "Bearer "))
		m.mu.Lock()
		profile, ok := m.tokens[token]
		m.userInfoCalls[token]++
		callNum := m.userInfoCalls[token]
		m.mu.Unlock()
		if !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if profile.FailSecondInfo && callNum >= 2 {
			http.Error(w, "upstream temporary failure", http.StatusInternalServerError)
			return
		}
		payload := map[string]any{
			"sub":   profile.Sub,
			"name":  profile.Name,
			"email": profile.Email,
		}
		if profile.EmailVerified != nil {
			payload["email_verified"] = *profile.EmailVerified
		}
		w.Header().Set("Content-Type", "application/json")
		raw, _ := common.Marshal(payload)
		_, _ = w.Write(raw)
	})

	m.server = httptest.NewServer(mux)
	t.Cleanup(m.server.Close)
	return m
}

func (m *mockGoogleOAuthServer) registerCode(code string, challenge string, profile mockOAuthProfile) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.profiles[code] = profile
	m.challenges[code] = challenge
}

type agentOAuthTestFixture struct {
	db             *gorm.DB
	engine         *gin.Engine
	mockGoogle     *mockGoogleOAuthServer
	googleProvider *model.CustomOAuthProvider
	rootUser       *model.User
	mainUser       *model.User
	aliceUser      *model.User
	aliceAgent     *model.Agent
	bobUser        *model.User
	bobAgent       *model.Agent
	l2User         *model.User
	l2Agent        *model.Agent
	l3User         *model.User
	l3Agent        *model.Agent
}

func setupAgentOAuthFixtureWithDB(t *testing.T, db *gorm.DB, dbType common.DatabaseType) *agentOAuthTestFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	require.NoError(t, i18n.Init())

	oldDB := model.DB
	oldLogDB := model.LOG_DB
	oldRedis := common.RedisEnabled
	oldCfg := agent_setting.GetConfig()
	oldServerAddr := system_setting.ServerAddress
	oldReg := common.RegisterEnabled
	oldPassLogin := common.PasswordLoginEnabled
	oldQuotaNew := common.QuotaForNewUser
	oldGenToken := constant.GenerateDefaultToken
	oldGitHub := common.GitHubOAuthEnabled
	oldCookieSecure := common.SessionCookieSecure

	model.DB = db
	model.LOG_DB = db
	common.SetDatabaseTypes(dbType, dbType)
	model.InitAgentDialectCols()
	common.RedisEnabled = false
	common.RegisterEnabled = true
	common.PasswordLoginEnabled = true
	common.QuotaForNewUser = 999999 // Non-zero platform gift to prove agent OAuth never grants it.
	constant.GenerateDefaultToken = false
	common.GitHubOAuthEnabled = true
	common.SessionCookieSecure = true
	system_setting.ServerAddress = "https://new.28.al"
	agent_setting.SetConfig(agent_setting.Config{
		Enabled:       true,
		OAuthEnabled:  model.BoolPtr(true),
		RootDomain:    "28.al",
		PrimaryDomain: "new.28.al",
	})
	_ = service.InvalidateAgentDomainCache(t.Context())
	_ = service.InvalidateAgentPricingCache(t.Context())

	t.Cleanup(func() {
		oauth.UnregisterCustomProvider("google")
		model.DB = oldDB
		model.LOG_DB = oldLogDB
		common.RedisEnabled = oldRedis
		common.RegisterEnabled = oldReg
		common.PasswordLoginEnabled = oldPassLogin
		common.QuotaForNewUser = oldQuotaNew
		constant.GenerateDefaultToken = oldGenToken
		common.GitHubOAuthEnabled = oldGitHub
		common.SessionCookieSecure = oldCookieSecure
		system_setting.ServerAddress = oldServerAddr
		agent_setting.SetConfig(oldCfg)
		_ = service.InvalidateAgentDomainCache(t.Context())
		_ = service.InvalidateAgentPricingCache(t.Context())
	})

	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.UserSession{},
		&model.AuthFlow{},
		&model.UserAccessToken{},
		&model.CustomOAuthProvider{},
		&model.UserOAuthBinding{},
		&model.Token{},
		&model.Log{},
		&model.AuditLog{},
		&model.TwoFA{},
		&model.PasskeyCredential{},
		&model.SystemTask{},
		&model.Agent{},
		&model.AgentSubUser{},
		&model.AgentPricingTemplate{},
		&model.AgentPriceRule{},
		&model.AgentLedger{},
		&model.AgentProfitRecord{},
		&model.AgentAuditLog{},
		&model.Option{},
	))

	mockGoogle := newMockGoogleOAuthServer(t)
	googleProvider := &model.CustomOAuthProvider{
		Name:                  "Google",
		Slug:                  "google",
		Enabled:               true,
		ClientId:              "google-client-id-test",
		ClientSecret:          "google-client-secret-test",
		AuthorizationEndpoint: mockGoogle.server.URL + "/authorize",
		TokenEndpoint:         mockGoogle.server.URL + "/token",
		UserInfoEndpoint:      mockGoogle.server.URL + "/userinfo",
		Scopes:                "openid email profile",
		UserIdField:           "sub",
		UsernameField:         "preferred_username",
		DisplayNameField:      "name",
		EmailField:            "email",
		AuthStyle:             oauth.AuthStyleInParams,
	}
	require.NoError(t, model.CreateCustomOAuthProvider(googleProvider))
	oauth.RegisterOrUpdateCustomProvider(googleProvider)

	// Create root user, direct main user, L1 alice, L1 bob, L2 under alice, L3 under l2.
	rootPass, err := common.HashAccountPassword("RootPass1234!")
	require.NoError(t, err)
	rootUser := &model.User{
		Username: "root_oauth", Password: rootPass, DisplayName: "Root",
		Role: common.RoleRootUser, Status: common.UserStatusEnabled, Group: "default",
		Email: "root@28.al", AffCode: "R001", AuthVersion: 1,
	}
	require.NoError(t, db.Create(rootUser).Error)

	mainPass, err := common.HashAccountPassword("MainPass1234!")
	require.NoError(t, err)
	mainUser := &model.User{
		Username: "main_customer", Password: mainPass, DisplayName: "Main Customer",
		Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default",
		Email: "main@28.al", AffCode: "M001", AuthVersion: 1,
	}
	require.NoError(t, db.Create(mainUser).Error)

	aliceUser := &model.User{
		Username: "alice_owner", Password: mainPass, DisplayName: "Alice",
		Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default",
		Quota: 500000, Email: "alice@28.al", AffCode: "A001", AuthVersion: 1,
	}
	require.NoError(t, db.Create(aliceUser).Error)

	allowSubAgent := 1
	maxSubAgents10 := 10
	maxSubAgents5 := 5
	aliceAgent, _, err := model.CreateAgentTx(model.CreateAgentParams{
		UserID:                aliceUser.Id,
		Name:                  "Alice AI",
		SubdomainPrefix:       "alice",
		BrandName:             "Alice Studio",
		DefaultWholesaleRatio: decimal.RequireFromString("0.700000"),
		DefaultSubUserGroup:   "default",
		AllowSelfRegister:     1,
		AllowCreateSubAgent:   &allowSubAgent,
		MaxSubAgents:          &maxSubAgents10,
		RegisterWelcomeQuota:  50000,
		OperatorUserID:        rootUser.Id,
		OperatorRole:          "root",
	})
	require.NoError(t, err)

	bobUser := &model.User{
		Username: "bob_owner", Password: mainPass, DisplayName: "Bob",
		Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default",
		Quota: 500000, Email: "bob@28.al", AffCode: "B001", AuthVersion: 1,
	}
	require.NoError(t, db.Create(bobUser).Error)

	bobAgent, _, err := model.CreateAgentTx(model.CreateAgentParams{
		UserID:                bobUser.Id,
		Name:                  "Bob AI",
		SubdomainPrefix:       "bob",
		BrandName:             "Bob Studio",
		DefaultWholesaleRatio: decimal.RequireFromString("0.700000"),
		DefaultSubUserGroup:   "default",
		AllowSelfRegister:     1,
		RegisterWelcomeQuota:  10000,
		OperatorUserID:        rootUser.Id,
		OperatorRole:          "root",
	})
	require.NoError(t, err)

	// Create L2 under Alice and L3 under L2.
	l2Agent, l2User, _, err := model.CreateChildAgentTx(model.CreateChildAgentParams{
		ParentAgentID:         aliceAgent.ID,
		Username:              "l2_owner",
		Password:              "SubAgent1234!",
		Email:                 "l2@28.al",
		Name:                  "L2 AI",
		SubdomainPrefix:       "l2agent",
		BrandName:             "L2 Studio",
		DefaultWholesaleRatio: decimal.RequireFromString("0.800000"),
		AllowSelfRegister:     1,
		AllowCreateSubAgent:   &allowSubAgent,
		MaxSubAgents:          &maxSubAgents5,
		InitialTransferQuota:  50000,
		IdempotencyKey:        "test-l2-init-01",
		OperatorUserID:        aliceUser.Id,
		OperatorRole:          "agent",
	})
	require.NoError(t, err)

	l3Agent, l3User, _, err := model.CreateChildAgentTx(model.CreateChildAgentParams{
		ParentAgentID:         l2Agent.ID,
		Username:              "l3_owner",
		Password:              "SubAgent1234!",
		Email:                 "l3@28.al",
		Name:                  "L3 AI",
		SubdomainPrefix:       "l3agent",
		BrandName:             "L3 Studio",
		DefaultWholesaleRatio: decimal.RequireFromString("0.900000"),
		AllowSelfRegister:     1,
		InitialTransferQuota:  20000,
		IdempotencyKey:        "test-l3-init-01",
		OperatorUserID:        l2User.Id,
		OperatorRole:          "agent",
	})
	require.NoError(t, err)

	_ = service.InvalidateAgentDomainCache(t.Context())

	engine := gin.New()
	engine.Use(middleware.AgentDomainResolver())
	api := engine.Group("/api")
	{
		api.GET("/status", GetStatus)
		api.GET("/verify/methods", middleware.UserAuth(), GetVerificationMethods)
		api.POST("/verify", middleware.UserAuth(), UniversalVerify)
		api.PUT("/user/self", middleware.UserAuth(), UpdateSelf)
		api.GET("/user/oauth/bindings", middleware.UserAuth(), GetUserOAuthBindings)
		api.DELETE("/user/oauth/bindings/:provider_id", middleware.UserAuth(), UnbindCustomOAuth)
		agentOAuth := api.Group("/agent/oauth")
		{
			agentOAuth.POST("/start", middleware.TryUserAuth(), AgentOAuthStart)
			agentOAuth.GET("/callback/:provider", AgentOAuthCallback)
			agentOAuth.POST("/exchange", middleware.SessionCookieOriginGuard(), middleware.TryUserAuth(), AgentOAuthExchange)
		}
	}

	return &agentOAuthTestFixture{
		db:             db,
		engine:         engine,
		mockGoogle:     mockGoogle,
		googleProvider: googleProvider,
		rootUser:       rootUser,
		mainUser:       mainUser,
		aliceUser:      aliceUser,
		aliceAgent:     aliceAgent,
		bobUser:        bobUser,
		bobAgent:       bobAgent,
		l2User:         l2User,
		l2Agent:        l2Agent,
		l3User:         l3User,
		l3Agent:        l3Agent,
	}
}

func setupAgentOAuthFixture(t *testing.T) *agentOAuthTestFixture {
	t.Helper()
	dsn := fmt.Sprintf("file:%s_%d?mode=memory&cache=shared", t.Name(), time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return setupAgentOAuthFixtureWithDB(t, db, common.DatabaseTypeSQLite)
}

func (f *agentOAuthTestFixture) doJSONWithCookie(method, host, path string, body any, headers map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	if body != nil {
		raw, _ := common.Marshal(body)
		buf.Write(raw)
	}
	req := httptest.NewRequest(method, "https://"+host+path, &buf)
	req.Host = host
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	for _, ck := range cookies {
		if ck != nil {
			req.AddCookie(ck)
		}
	}
	rec := httptest.NewRecorder()
	f.engine.ServeHTTP(rec, req)
	return rec
}

func (f *agentOAuthTestFixture) doJSON(method, host, path string, body any, headers map[string]string) *httptest.ResponseRecorder {
	return f.doJSONWithCookie(method, host, path, body, headers)
}

func findCookie(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, ck := range rec.Result().Cookies() {
		if ck.Name == name {
			return ck
		}
	}
	return nil
}

func buildMockIDToken(claims map[string]any) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	rawClaims, _ := common.Marshal(claims)
	payload := base64.RawURLEncoding.EncodeToString(rawClaims)
	return header + "." + payload + ".mock-signature"
}

func (f *agentOAuthTestFixture) startAndCallback(t *testing.T, subHost string, startBody map[string]any, headers map[string]string, code string, profile mockOAuthProfile) (state string, authURL *url.URL, callbackRec *httptest.ResponseRecorder, ticket string, nonceCookie *http.Cookie) {
	t.Helper()
	startRec := f.doJSON(http.MethodPost, subHost, "/api/agent/oauth/start", startBody, headers)
	require.Equal(t, http.StatusOK, startRec.Code, startRec.Body.String())

	nonceCookie = findCookie(startRec, service.AgentOAuthBrowserNonceCookie)
	require.NotNil(t, nonceCookie, "start must issue host-only HttpOnly browser-binding nonce cookie")
	assert.True(t, nonceCookie.HttpOnly)
	assert.Equal(t, http.SameSiteStrictMode, nonceCookie.SameSite)
	assert.Equal(t, "/api/agent/oauth/exchange", nonceCookie.Path)
	assert.Equal(t, common.SessionCookieSecure, nonceCookie.Secure)

	var startResp struct {
		Success bool `json:"success"`
		Data    struct {
			AuthorizationURL string `json:"authorization_url"`
			State            string `json:"state"`
			ExpiresAt        int64  `json:"expires_at"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(startRec.Body.Bytes(), &startResp))
	require.True(t, startResp.Success)
	require.NotEmpty(t, startResp.Data.State)

	parsedAuthURL, err := url.Parse(startResp.Data.AuthorizationURL)
	require.NoError(t, err)
	q := parsedAuthURL.Query()
	assert.Equal(t, "https://new.28.al/api/agent/oauth/callback/google", q.Get("redirect_uri"))
	assert.Equal(t, "S256", q.Get("code_challenge_method"))
	assert.NotEmpty(t, q.Get("code_challenge"))
	assert.NotEmpty(t, q.Get("nonce"))
	assert.Equal(t, startResp.Data.State, q.Get("state"))

	f.mockGoogle.registerCode(code, q.Get("code_challenge"), profile)

	cbReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("https://new.28.al/api/agent/oauth/callback/google?code=%s&state=%s", url.QueryEscape(code), url.QueryEscape(startResp.Data.State)), nil)
	cbReq.Host = "new.28.al"
	cbRec := httptest.NewRecorder()
	f.engine.ServeHTTP(cbRec, cbReq)

	loc := cbRec.Header().Get("Location")
	if cbRec.Code == http.StatusFound {
		parsedLoc, parseErr := url.Parse(loc)
		require.NoError(t, parseErr)
		ticket = parsedLoc.Query().Get("ticket")
	}
	return startResp.Data.State, parsedAuthURL, cbRec, ticket, nonceCookie
}

func (f *agentOAuthTestFixture) issueSessionBearer(t *testing.T, user *model.User) (string, *service.AuthBundle) {
	t.Helper()
	bundle, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "test-agent")
	require.NoError(t, err)
	return "Bearer " + bundle.AccessToken, bundle
}

func TestAgentOAuthStatusOverridesAndKillSwitches(t *testing.T) {
	f := setupAgentOAuthFixture(t)

	// 1. Active subdomain with default allow_oauth_login=true exposes custom_oauth_providers + agent_oauth_enabled=true,
	// while built-in OAuth/Passkey remain strictly disabled.
	rec := f.doJSON(http.MethodGet, "alice.28.al", "/api/status", nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var statusResp struct {
		Success bool           `json:"success"`
		Data    map[string]any `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &statusResp))
	assert.Equal(t, true, statusResp.Data["agent_oauth_enabled"])
	assert.Equal(t, false, statusResp.Data["github_oauth"])
	assert.Equal(t, false, statusResp.Data["discord_oauth"])
	assert.Equal(t, false, statusResp.Data["passkey_login"])
	providers, ok := statusResp.Data["custom_oauth_providers"].([]any)
	require.True(t, ok, "custom_oauth_providers should be preserved when enabled")
	require.Len(t, providers, 1)

	// 2. Per-agent toggle off strips custom_oauth_providers and sets agent_oauth_enabled=false.
	cfgOff := model.DefaultAgentPortalConfig()
	cfgOff.AllowOAuthLogin = model.BoolPtr(false)
	_, _, err := model.UpdateAgentTx(f.aliceAgent.ID, model.UpdateAgentParams{PortalConfig: &cfgOff})
	require.NoError(t, err)
	_ = service.InvalidateAgentDomainCache(t.Context())

	rec = f.doJSON(http.MethodGet, "alice.28.al", "/api/status", nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	statusResp.Data = nil
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &statusResp))
	assert.Equal(t, false, statusResp.Data["agent_oauth_enabled"])
	_, exists := statusResp.Data["custom_oauth_providers"]
	assert.False(t, exists)

	// Start also fails closed with 403 when per-agent toggle is off.
	startRec := f.doJSON(http.MethodPost, "alice.28.al", "/api/agent/oauth/start", map[string]any{"provider": "google", "intent": "login"}, nil)
	assert.Equal(t, http.StatusForbidden, startRec.Code)

	// Restore per-agent toggle on, then test global kill switch AGENT_OAUTH_ENABLED=false.
	cfgOn := model.DefaultAgentPortalConfig()
	cfgOn.AllowOAuthLogin = model.BoolPtr(true)
	_, _, err = model.UpdateAgentTx(f.aliceAgent.ID, model.UpdateAgentParams{PortalConfig: &cfgOn})
	require.NoError(t, err)
	_ = service.InvalidateAgentDomainCache(t.Context())

	agent_setting.SetOAuthEnabled(false)
	rec = f.doJSON(http.MethodGet, "alice.28.al", "/api/status", nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	statusResp.Data = nil
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &statusResp))
	assert.Equal(t, false, statusResp.Data["agent_oauth_enabled"])
	_, exists = statusResp.Data["custom_oauth_providers"]
	assert.False(t, exists)

	startRec = f.doJSON(http.MethodPost, "alice.28.al", "/api/agent/oauth/start", map[string]any{"provider": "google", "intent": "login"}, nil)
	assert.Equal(t, http.StatusForbidden, startRec.Code)
}

func TestAgentOAuthNewSubUserRegistrationAndAccountingConservation(t *testing.T) {
	f := setupAgentOAuthFixture(t)

	verified := true
	_, _, cbRec, ticket, nonceCookie := f.startAndCallback(
		t,
		"alice.28.al",
		map[string]any{"provider": "google", "intent": "login"},
		nil,
		"code_new_user_1",
		mockOAuthProfile{
			Sub:           "google-sub-new-001",
			Name:          "New Google Customer",
			Email:         "newcustomer@example.com",
			EmailVerified: &verified,
		},
	)
	require.Equal(t, http.StatusFound, cbRec.Code)
	assert.Equal(t, "no-store", cbRec.Header().Get("Cache-Control"))
	assert.Equal(t, "no-referrer", cbRec.Header().Get("Referrer-Policy"))
	assert.True(t, strings.HasPrefix(cbRec.Header().Get("Location"), "https://alice.28.al/oauth/agent-callback?ticket="))
	require.NotEmpty(t, ticket)

	// Verify mock Google received exact primary callback URI & non-empty PKCE verifier.
	f.mockGoogle.mu.Lock()
	assert.Equal(t, "https://new.28.al/api/agent/oauth/callback/google", f.mockGoogle.lastReq.RedirectURI)
	assert.NotEmpty(t, f.mockGoogle.lastReq.CodeVerifier)
	f.mockGoogle.mu.Unlock()

	// Exchange ticket on alice.28.al with matching same-origin header & browser-binding nonce cookie.
	exRec := f.doJSONWithCookie(http.MethodPost, "alice.28.al", "/api/agent/oauth/exchange",
		map[string]any{"ticket": ticket},
		map[string]string{"Origin": "https://alice.28.al"},
		nonceCookie,
	)
	require.Equal(t, http.StatusOK, exRec.Code, exRec.Body.String())

	// Browser-binding nonce cookie is cleared (MaxAge < 0) on exchange completion.
	clearedNonce := findCookie(exRec, service.AgentOAuthBrowserNonceCookie)
	require.NotNil(t, clearedNonce)
	assert.Less(t, clearedNonce.MaxAge, 0)

	// Assert HttpOnly SameSite=Strict refresh cookie issued.
	cookies := exRec.Result().Cookies()
	var hasRefreshCookie bool
	for _, ck := range cookies {
		if ck.Name == "new_api_refresh" {
			hasRefreshCookie = true
			assert.True(t, ck.HttpOnly)
			assert.Equal(t, http.SameSiteStrictMode, ck.SameSite)
		}
	}
	assert.True(t, hasRefreshCookie, "refresh cookie must be issued on subdomain exchange")

	var loginResp struct {
		Success bool `json:"success"`
		Data    struct {
			AccessToken string `json:"access_token"`
			User        struct {
				Id       int    `json:"id"`
				Username string `json:"username"`
				Quota    int    `json:"quota"`
			} `json:"user"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(exRec.Body.Bytes(), &loginResp))
	require.True(t, loginResp.Success)
	assert.NotEmpty(t, loginResp.Data.AccessToken)
	assert.True(t, strings.HasPrefix(loginResp.Data.User.Username, "google_"))
	// Strictly ZERO platform QuotaForNewUser (999999); only agent's RegisterWelcomeQuota (50000).
	assert.Equal(t, 50000, loginResp.Data.User.Quota)

	// Verify DB user has empty password and is bound to alice_agent + user_oauth_bindings.
	createdUser, err := model.GetUserById(loginResp.Data.User.Id, true)
	require.NoError(t, err)
	assert.Empty(t, createdUser.Password)
	assert.Equal(t, "newcustomer@example.com", createdUser.Email)

	sub, err := model.GetAgentSubUserByUserID(createdUser.Id)
	require.NoError(t, err)
	assert.Equal(t, f.aliceAgent.ID, sub.AgentID)
	assert.Equal(t, model.AgentSubUserSourceSelfRegister, sub.Source)

	var bonusLedger model.AgentLedger
	require.NoError(t, f.db.Where("agent_id = ? AND sub_user_id = ? AND type = ?", f.aliceAgent.ID, createdUser.Id, model.AgentLedgerTypeRegisterBonus).First(&bonusLedger).Error)
	assert.Equal(t, int64(50000), bonusLedger.Amount)

	// Mathematical conservation: Diff_local == 0 && Diff_tree == 0!
	reconcileLocal, err := service.ReconcileAgent(f.aliceAgent.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(0), reconcileLocal.Diff)

	reconcileTree, err := service.ReconcileAgentTree(f.aliceAgent.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(0), reconcileTree.Diff)
}

func TestAgentOAuthLoginIsolationMatrix(t *testing.T) {
	f := setupAgentOAuthFixture(t)

	// Create Alice's sub-user and Bob's sub-user.
	aliceSub, _, _, err := model.CreateAgentSubUserTx(model.CreateAgentSubUserParams{
		AgentID: f.aliceAgent.ID, Username: "alice_sub_oauth", Password: "Password1234!", Email: "alicesub@28.al",
	})
	require.NoError(t, err)
	bobSub, _, _, err := model.CreateAgentSubUserTx(model.CreateAgentSubUserParams{
		AgentID: f.bobAgent.ID, Username: "bob_sub_oauth", Password: "Password1234!", Email: "bobsub@28.al",
	})
	require.NoError(t, err)

	// Bind Google subjects to every role.
	bindGoogle := func(userID int, sub string) {
		require.NoError(t, model.CreateUserOAuthBinding(&model.UserOAuthBinding{
			UserId: userID, ProviderId: f.googleProvider.Id, ProviderUserId: sub,
		}))
	}
	bindGoogle(f.rootUser.Id, "sub-root")
	bindGoogle(f.mainUser.Id, "sub-main")
	bindGoogle(f.aliceUser.Id, "sub-alice-l1")
	bindGoogle(f.l2User.Id, "sub-l2")
	bindGoogle(f.l3User.Id, "sub-l3")
	bindGoogle(aliceSub.Id, "sub-alice-sub")
	bindGoogle(bobSub.Id, "sub-bob-sub")

	cases := []struct {
		name        string
		host        string
		googleSub   string
		wantAllowed bool
	}{
		{"alice sub_user on alice.28.al", "alice.28.al", "sub-alice-sub", true},
		{"bob sub_user on alice.28.al denied", "alice.28.al", "sub-bob-sub", false},
		{"main_user on alice.28.al denied", "alice.28.al", "sub-main", false},
		{"root admin on alice.28.al denied", "alice.28.al", "sub-root", false},
		{"L1 alice owner on own alice.28.al", "alice.28.al", "sub-alice-l1", true},
		{"L1 alice owner on bob.28.al denied", "bob.28.al", "sub-alice-l1", false},
		{"L2 owner on own l2agent.28.al", "l2agent.28.al", "sub-l2", true},
		{"L2 owner on direct parent alice.28.al fallback", "alice.28.al", "sub-l2", true},
		{"L2 owner on bob.28.al denied", "bob.28.al", "sub-l2", false},
		{"L3 owner on own l3agent.28.al", "l3agent.28.al", "sub-l3", true},
		{"L3 owner on direct parent l2agent.28.al fallback", "l2agent.28.al", "sub-l3", true},
		{"L3 owner on grandparent L1 alice.28.al denied", "alice.28.al", "sub-l3", false},
	}

	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, cbRec, ticket, nonceCookie := f.startAndCallback(
				t,
				tc.host,
				map[string]any{"provider": "google", "intent": "login"},
				nil,
				fmt.Sprintf("matrix_code_%d", i),
				mockOAuthProfile{Sub: tc.googleSub, Name: tc.name},
			)
			require.Equal(t, http.StatusFound, cbRec.Code)
			require.NotEmpty(t, ticket)

			exRec := f.doJSONWithCookie(http.MethodPost, tc.host, "/api/agent/oauth/exchange",
				map[string]any{"ticket": ticket},
				map[string]string{"Origin": "https://" + tc.host},
				nonceCookie,
			)
			if tc.wantAllowed {
				assert.Equal(t, http.StatusOK, exRec.Code, exRec.Body.String())
				assert.NotNil(t, findCookie(exRec, "new_api_refresh"))
			} else {
				assert.Equal(t, http.StatusForbidden, exRec.Code, exRec.Body.String())
				assert.Nil(t, findCookie(exRec, "new_api_refresh"))
				assert.Contains(t, exRec.Body.String(), "AGENT_OAUTH_DOMAIN_MISMATCH")
			}
		})
	}
}

func TestAgentOAuthRegistrationGuardsEmailAndVerifiedChecks(t *testing.T) {
	f := setupAgentOAuthFixture(t)

	// 1. Existing email collision (main site user's email) -> rejected, never merged!
	verified := true
	_, _, cbRec, ticket, nonceCookie := f.startAndCallback(
		t,
		"alice.28.al",
		map[string]any{"provider": "google", "intent": "login"},
		nil,
		"code_email_collision",
		mockOAuthProfile{Sub: "sub-email-collide", Name: "Collision", Email: "main@28.al", EmailVerified: &verified},
	)
	require.Equal(t, http.StatusFound, cbRec.Code)
	exRec := f.doJSONWithCookie(http.MethodPost, "alice.28.al", "/api/agent/oauth/exchange",
		map[string]any{"ticket": ticket}, map[string]string{"Origin": "https://alice.28.al"}, nonceCookie)
	assert.Equal(t, http.StatusConflict, exRec.Code)
	assert.Contains(t, exRec.Body.String(), "EMAIL_ALREADY_TAKEN")
	assert.False(t, model.IsProviderUserIdTaken(f.googleProvider.Id, "sub-email-collide"))

	// 2. email_verified=false -> rejected cleanly!
	unverified := false
	_, _, cbRec, ticket, nonceCookie = f.startAndCallback(
		t,
		"alice.28.al",
		map[string]any{"provider": "google", "intent": "login"},
		nil,
		"code_unverified_email",
		mockOAuthProfile{Sub: "sub-unverified", Name: "Unverified", Email: "unverified@example.com", EmailVerified: &unverified},
	)
	require.Equal(t, http.StatusFound, cbRec.Code)
	exRec = f.doJSONWithCookie(http.MethodPost, "alice.28.al", "/api/agent/oauth/exchange",
		map[string]any{"ticket": ticket}, map[string]string{"Origin": "https://alice.28.al"}, nonceCookie)
	assert.Equal(t, http.StatusForbidden, exRec.Code)
	assert.Contains(t, exRec.Body.String(), "OAUTH_EMAIL_UNVERIFIED")

	// 3. allow_self_register=0 -> rejected cleanly both in callback and under lockForUpdate in CreateAgentOAuthSubUserTx!
	disableSelfReg := 0
	_, _, err := model.UpdateAgentTx(f.aliceAgent.ID, model.UpdateAgentParams{AllowSelfRegister: &disableSelfReg})
	require.NoError(t, err)
	_ = service.InvalidateAgentDomainCache(t.Context())

	_, _, _, directErr := model.CreateAgentOAuthSubUserTx(model.CreateAgentOAuthSubUserParams{
		AgentID: f.aliceAgent.ID, ProviderID: f.googleProvider.Id, ProviderSlug: "google",
		ProviderName: "Google", ProviderUserID: "sub-direct-locked-reg", DisplayName: "Blocked",
	})
	assert.ErrorIs(t, directErr, model.ErrAgentSelfRegisterDisabled)

	_, _, cbRec, ticket, nonceCookie = f.startAndCallback(
		t,
		"alice.28.al",
		map[string]any{"provider": "google", "intent": "login"},
		nil,
		"code_reg_disabled",
		mockOAuthProfile{Sub: "sub-reg-disabled", Name: "Blocked", Email: "blocked@example.com", EmailVerified: &verified},
	)
	require.Equal(t, http.StatusFound, cbRec.Code)
	exRec = f.doJSONWithCookie(http.MethodPost, "alice.28.al", "/api/agent/oauth/exchange",
		map[string]any{"ticket": ticket}, map[string]string{"Origin": "https://alice.28.al"}, nonceCookie)
	assert.Equal(t, http.StatusForbidden, exRec.Code)
	assert.Contains(t, exRec.Body.String(), "REGISTRATION_DISABLED")
}

func TestAgentOAuthSecurityReplayCrossSubdomainOriginAndErrors(t *testing.T) {
	f := setupAgentOAuthFixture(t)
	verified := true

	// 1. Start on primary domain is rejected (403).
	primaryStart := f.doJSON(http.MethodPost, "new.28.al", "/api/agent/oauth/start",
		map[string]any{"provider": "google", "intent": "login"}, nil)
	assert.Equal(t, http.StatusForbidden, primaryStart.Code)

	// 2. Callback on agent subdomain is rejected (403 HTML).
	subCbReq := httptest.NewRequest(http.MethodGet, "https://alice.28.al/api/agent/oauth/callback/google?code=x&state=y", nil)
	subCbReq.Host = "alice.28.al"
	subCbRec := httptest.NewRecorder()
	f.engine.ServeHTTP(subCbRec, subCbReq)
	assert.Equal(t, http.StatusForbidden, subCbRec.Code)
	assert.Equal(t, "no-store", subCbRec.Header().Get("Cache-Control"))
	assert.Equal(t, "no-referrer", subCbRec.Header().Get("Referrer-Policy"))

	// 3. State replay is rejected (400 HTML, never redirects).
	state, _, cbRec, ticket, nonceCookie := f.startAndCallback(
		t,
		"alice.28.al",
		map[string]any{"provider": "google", "intent": "login"},
		nil,
		"code_replay_1",
		mockOAuthProfile{Sub: "sub-replay-1", Name: "Replay User", Email: "replay1@example.com", EmailVerified: &verified},
	)
	require.Equal(t, http.StatusFound, cbRec.Code)
	require.NotEmpty(t, ticket)

	replayCbReq := httptest.NewRequest(http.MethodGet, "https://new.28.al/api/agent/oauth/callback/google?code=code_replay_1&state="+url.QueryEscape(state), nil)
	replayCbReq.Host = "new.28.al"
	replayCbRec := httptest.NewRecorder()
	f.engine.ServeHTTP(replayCbRec, replayCbReq)
	assert.Equal(t, http.StatusBadRequest, replayCbRec.Code)
	assert.Empty(t, replayCbRec.Header().Get("Location"))

	// 4. Cross-subdomain ticket theft (alice's ticket posted to bob.28.al) is rejected (403) and ticket is burned!
	theftRec := f.doJSONWithCookie(http.MethodPost, "bob.28.al", "/api/agent/oauth/exchange",
		map[string]any{"ticket": ticket}, map[string]string{"Origin": "https://bob.28.al"}, nonceCookie)
	assert.Equal(t, http.StatusForbidden, theftRec.Code)

	// Replaying the burned ticket on alice.28.al also fails (403)!
	afterTheftRec := f.doJSONWithCookie(http.MethodPost, "alice.28.al", "/api/agent/oauth/exchange",
		map[string]any{"ticket": ticket}, map[string]string{"Origin": "https://alice.28.al"}, nonceCookie)
	assert.Equal(t, http.StatusForbidden, afterTheftRec.Code)

	// 5. Normal ticket consumption succeeds once, then ticket replay fails (403).
	_, _, cbRec2, ticket2, nonceCookie2 := f.startAndCallback(
		t,
		"alice.28.al",
		map[string]any{"provider": "google", "intent": "login"},
		nil,
		"code_replay_2",
		mockOAuthProfile{Sub: "sub-replay-1", Name: "Replay User", Email: "replay1@example.com", EmailVerified: &verified},
	)
	require.Equal(t, http.StatusFound, cbRec2.Code)

	// Mismatched Origin on exchange is blocked by SessionCookieOriginGuard!
	badOriginRec := f.doJSONWithCookie(http.MethodPost, "alice.28.al", "/api/agent/oauth/exchange",
		map[string]any{"ticket": ticket2}, map[string]string{"Origin": "https://bob.28.al"}, nonceCookie2)
	assert.Equal(t, http.StatusForbidden, badOriginRec.Code)

	// Valid same-origin exchange succeeds once.
	okRec := f.doJSONWithCookie(http.MethodPost, "alice.28.al", "/api/agent/oauth/exchange",
		map[string]any{"ticket": ticket2}, map[string]string{"Origin": "https://alice.28.al"}, nonceCookie2)
	require.Equal(t, http.StatusOK, okRec.Code)

	// Ticket replay rejected.
	replayExRec := f.doJSONWithCookie(http.MethodPost, "alice.28.al", "/api/agent/oauth/exchange",
		map[string]any{"ticket": ticket2}, map[string]string{"Origin": "https://alice.28.al"}, nonceCookie2)
	assert.Equal(t, http.StatusForbidden, replayExRec.Code)

	// 6. Expired ticket rejected, and zero AuthVersion fails closed.
	expiredPayload, _ := common.Marshal(service.AgentOAuthTicketPayload{
		TargetAgentID:    f.aliceAgent.ID,
		TargetHost:       "alice.28.al",
		BrowserNonceHash: service.HashAgentOAuthBrowserNonce("test-nonce"),
		Intent:           model.AuthFlowIntentLogin,
		ProviderSlug:     "google",
	})
	expTicket, expFlow, err := model.CreateAuthFlow(model.AuthFlowCreate{
		Purpose:   service.AgentOAuthFlowPurposeTicket,
		Provider:  "google",
		Intent:    model.AuthFlowIntentLogin,
		Payload:   string(expiredPayload),
		ExpiresAt: time.Now().Add(time.Minute),
	})
	require.NoError(t, err)
	require.NoError(t, f.db.Model(&model.AuthFlow{}).Where("id = ?", expFlow.Id).Update("expires_at", time.Now().Add(-time.Minute)).Error)

	expRec := f.doJSONWithCookie(http.MethodPost, "alice.28.al", "/api/agent/oauth/exchange",
		map[string]any{"ticket": expTicket}, map[string]string{"Origin": "https://alice.28.al"},
		&http.Cookie{Name: service.AgentOAuthBrowserNonceCookie, Value: "test-nonce"})
	assert.Equal(t, http.StatusForbidden, expRec.Code)

	// Zero AuthVersion fails closed (P2-3).
	zeroAVPayload, _ := common.Marshal(service.AgentOAuthTicketPayload{
		TargetAgentID:    f.aliceAgent.ID,
		TargetHost:       "alice.28.al",
		BrowserNonceHash: service.HashAgentOAuthBrowserNonce("zero-av-nonce"),
		Intent:           model.AuthFlowIntentLogin,
		UserID:           f.aliceUser.Id,
		AuthVersion:      0,
		ProviderSlug:     "google",
	})
	zeroAVTicket, _, err := model.CreateAuthFlow(model.AuthFlowCreate{
		Purpose:   service.AgentOAuthFlowPurposeTicket,
		Provider:  "google",
		Intent:    model.AuthFlowIntentLogin,
		Payload:   string(zeroAVPayload),
		ExpiresAt: time.Now().Add(time.Minute),
	})
	require.NoError(t, err)
	zeroAVRec := f.doJSONWithCookie(http.MethodPost, "alice.28.al", "/api/agent/oauth/exchange",
		map[string]any{"ticket": zeroAVTicket}, map[string]string{"Origin": "https://alice.28.al"},
		&http.Cookie{Name: service.AgentOAuthBrowserNonceCookie, Value: "zero-av-nonce"})
	assert.Equal(t, http.StatusForbidden, zeroAVRec.Code)

	// 7. Provider ?error=access_denied returns 302 error ticket back to authoritative subdomain.
	startErrRec := f.doJSON(http.MethodPost, "alice.28.al", "/api/agent/oauth/start",
		map[string]any{"provider": "google", "intent": "login"}, nil)
	require.Equal(t, http.StatusOK, startErrRec.Code)
	errNonceCookie := findCookie(startErrRec, service.AgentOAuthBrowserNonceCookie)
	require.NotNil(t, errNonceCookie)
	var errStartResp struct {
		Data struct {
			State string `json:"state"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(startErrRec.Body.Bytes(), &errStartResp))
	errCbReq := httptest.NewRequest(http.MethodGet, "https://new.28.al/api/agent/oauth/callback/google?error=access_denied&state="+url.QueryEscape(errStartResp.Data.State), nil)
	errCbReq.Host = "new.28.al"
	errCbRec := httptest.NewRecorder()
	f.engine.ServeHTTP(errCbRec, errCbReq)
	require.Equal(t, http.StatusFound, errCbRec.Code)
	parsedLoc, err := url.Parse(errCbRec.Header().Get("Location"))
	require.NoError(t, err)
	assert.Equal(t, "alice.28.al", parsedLoc.Host)
	errTicket := parsedLoc.Query().Get("ticket")
	require.NotEmpty(t, errTicket)
	errExRec := f.doJSONWithCookie(http.MethodPost, "alice.28.al", "/api/agent/oauth/exchange",
		map[string]any{"ticket": errTicket}, map[string]string{"Origin": "https://alice.28.al"}, errNonceCookie)
	assert.Equal(t, http.StatusBadRequest, errExRec.Code)
	assert.Contains(t, errExRec.Body.String(), "OAUTH_PROVIDER_ERROR")
}

func TestAgentOAuthBindVerifyAndUnbindLifecycle(t *testing.T) {
	f := setupAgentOAuthFixture(t)

	// 1. Existing password sub-user binds Google via step-up password proof + broker bind flow.
	pwSub, _, _, err := model.CreateAgentSubUserTx(model.CreateAgentSubUserParams{
		AgentID: f.aliceAgent.ID, Username: "pw_sub_bind", Password: "SubPassword123!", Email: "pwsub@28.al",
	})
	require.NoError(t, err)
	pwBearer, _ := f.issueSessionBearer(t, pwSub)

	verifyRec := f.doJSON(http.MethodPost, "alice.28.al", "/api/verify", map[string]any{
		"method":   "password",
		"scope":    service.VerificationScopeAccountBind,
		"context":  map[string]any{"provider": "google"},
		"password": "SubPassword123!",
	}, map[string]string{"Authorization": pwBearer})
	require.Equal(t, http.StatusOK, verifyRec.Code, verifyRec.Body.String())
	var proofResp struct {
		Success bool                  `json:"success"`
		Data    service.SecurityProof `json:"data"`
	}
	require.NoError(t, common.Unmarshal(verifyRec.Body.Bytes(), &proofResp))
	require.True(t, proofResp.Success)
	require.NotEmpty(t, proofResp.Data.ProofToken)

	_, _, cbRec, bindTicket, bindCookie := f.startAndCallback(
		t,
		"alice.28.al",
		map[string]any{"provider": "google", "intent": "bind"},
		map[string]string{
			"Authorization":    pwBearer,
			"X-Security-Proof": proofResp.Data.ProofToken,
		},
		"code_bind_1",
		mockOAuthProfile{Sub: "google-bound-pwsub", Name: "PW Sub Google"},
	)
	require.Equal(t, http.StatusFound, cbRec.Code)
	require.NotEmpty(t, bindTicket)
	// P0-1 invariant: /callback must NOT mutate user_oauth_bindings before /exchange!
	assert.False(t, model.IsProviderUserIdTaken(f.googleProvider.Id, "google-bound-pwsub"))

	exBindRec := f.doJSONWithCookie(http.MethodPost, "alice.28.al", "/api/agent/oauth/exchange",
		map[string]any{"ticket": bindTicket},
		map[string]string{"Origin": "https://alice.28.al", "Authorization": pwBearer},
		bindCookie,
	)
	require.Equal(t, http.StatusOK, exBindRec.Code, exBindRec.Body.String())
	assert.Contains(t, exBindRec.Body.String(), `"bound":true`)

	binding, err := model.GetUserOAuthBinding(pwSub.Id, f.googleProvider.Id)
	require.NoError(t, err)
	assert.Equal(t, "google-bound-pwsub", binding.ProviderUserId)

	// Attempting to bind the same Google subject to another sub-user fails cleanly.
	pwSub2, _, _, err := model.CreateAgentSubUserTx(model.CreateAgentSubUserParams{
		AgentID: f.aliceAgent.ID, Username: "pw_sub_bind2", Password: "SubPassword123!", Email: "pwsub2@28.al",
	})
	require.NoError(t, err)
	pwBearer2, _ := f.issueSessionBearer(t, pwSub2)
	verifyRec2 := f.doJSON(http.MethodPost, "alice.28.al", "/api/verify", map[string]any{
		"method":   "password",
		"scope":    service.VerificationScopeAccountBind,
		"context":  map[string]any{"provider": "google"},
		"password": "SubPassword123!",
	}, map[string]string{"Authorization": pwBearer2})
	require.Equal(t, http.StatusOK, verifyRec2.Code)
	require.NoError(t, common.Unmarshal(verifyRec2.Body.Bytes(), &proofResp))

	_, _, cbRecDup, dupTicket, dupCookie := f.startAndCallback(
		t,
		"alice.28.al",
		map[string]any{"provider": "google", "intent": "bind"},
		map[string]string{
			"Authorization":    pwBearer2,
			"X-Security-Proof": proofResp.Data.ProofToken,
		},
		"code_bind_dup",
		mockOAuthProfile{Sub: "google-bound-pwsub", Name: "Duplicate"},
	)
	require.Equal(t, http.StatusFound, cbRecDup.Code)
	exDupRec := f.doJSONWithCookie(http.MethodPost, "alice.28.al", "/api/agent/oauth/exchange",
		map[string]any{"ticket": dupTicket},
		map[string]string{"Origin": "https://alice.28.al", "Authorization": pwBearer2},
		dupCookie,
	)
	assert.Equal(t, http.StatusConflict, exDupRec.Code)
	assert.Contains(t, exDupRec.Body.String(), "ACCOUNT_ALREADY_BOUND")

	// 2. Passwordless Google-registered sub-user completes step-up `verify` to set password, then unbinds Google!
	verified := true
	_, _, cbReg, regTicket, regCookie := f.startAndCallback(
		t,
		"alice.28.al",
		map[string]any{"provider": "google", "intent": "login"},
		nil,
		"code_pwless_reg",
		mockOAuthProfile{Sub: "google-pwless-01", Name: "Passwordless Sub", Email: "pwless@example.com", EmailVerified: &verified},
	)
	require.Equal(t, http.StatusFound, cbReg.Code)
	exReg := f.doJSONWithCookie(http.MethodPost, "alice.28.al", "/api/agent/oauth/exchange",
		map[string]any{"ticket": regTicket}, map[string]string{"Origin": "https://alice.28.al"}, regCookie)
	require.Equal(t, http.StatusOK, exReg.Code)

	var regLoginResp struct {
		Data struct {
			AccessToken string `json:"access_token"`
			User        struct {
				Id int `json:"id"`
			} `json:"user"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(exReg.Body.Bytes(), &regLoginResp))
	pwlessBearer := "Bearer " + regLoginResp.Data.AccessToken

	// Check /api/verify/methods returns oauth with google available.
	methodsRec := f.doJSON(http.MethodGet, "alice.28.al", "/api/verify/methods?scope="+service.VerificationScopePasswordSet, nil, map[string]string{"Authorization": pwlessBearer})
	require.Equal(t, http.StatusOK, methodsRec.Code)
	assert.Contains(t, methodsRec.Body.String(), `"method":"oauth"`)
	assert.Contains(t, methodsRec.Body.String(), `"slug":"google"`)

	// Wrong Google account on step-up verify -> rejected (OAUTH_ACCOUNT_MISMATCH).
	_, _, cbWrongVerify, wrongVerifyTicket, wrongVerifyCookie := f.startAndCallback(
		t,
		"alice.28.al",
		map[string]any{"provider": "google", "intent": "verify", "scope": service.VerificationScopePasswordSet},
		map[string]string{"Authorization": pwlessBearer},
		"code_verify_wrong",
		mockOAuthProfile{Sub: "google-someone-else", Name: "Wrong Account"},
	)
	require.Equal(t, http.StatusFound, cbWrongVerify.Code)
	exWrongVerify := f.doJSONWithCookie(http.MethodPost, "alice.28.al", "/api/agent/oauth/exchange",
		map[string]any{"ticket": wrongVerifyTicket},
		map[string]string{"Origin": "https://alice.28.al", "Authorization": pwlessBearer},
		wrongVerifyCookie,
	)
	assert.Equal(t, http.StatusForbidden, exWrongVerify.Code)
	assert.Contains(t, exWrongVerify.Body.String(), "OAUTH_ACCOUNT_MISMATCH")

	// Matching Google account on step-up verify -> issues valid SecurityProof!
	_, _, cbVerify, verifyTicket, verifyCookie := f.startAndCallback(
		t,
		"alice.28.al",
		map[string]any{"provider": "google", "intent": "verify", "scope": service.VerificationScopePasswordSet},
		map[string]string{"Authorization": pwlessBearer},
		"code_verify_ok",
		mockOAuthProfile{Sub: "google-pwless-01", Name: "Passwordless Sub"},
	)
	require.Equal(t, http.StatusFound, cbVerify.Code)
	exVerify := f.doJSONWithCookie(http.MethodPost, "alice.28.al", "/api/agent/oauth/exchange",
		map[string]any{"ticket": verifyTicket},
		map[string]string{"Origin": "https://alice.28.al", "Authorization": pwlessBearer},
		verifyCookie,
	)
	require.Equal(t, http.StatusOK, exVerify.Code, exVerify.Body.String())

	var verifyExResp struct {
		Success bool `json:"success"`
		Data    struct {
			Intent   string                `json:"intent"`
			Provider string                `json:"provider"`
			Proof    service.SecurityProof `json:"proof"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(exVerify.Body.Bytes(), &verifyExResp))
	require.True(t, verifyExResp.Success)
	assert.Equal(t, "verify", verifyExResp.Data.Intent)
	assert.Equal(t, "oauth", verifyExResp.Data.Proof.Method)
	assert.Equal(t, service.VerificationScopePasswordSet, verifyExResp.Data.Proof.Scope)
	require.NotEmpty(t, verifyExResp.Data.Proof.ProofToken)

	// Unbinding Google BEFORE setting a password fails with LAST_LOGIN_METHOD (prevents lockout!).
	_, _, cbUnbindVerify1, unbindTicket1, unbindCookie1 := f.startAndCallback(
		t,
		"alice.28.al",
		map[string]any{
			"provider": "google",
			"intent":   "verify",
			"scope":    service.VerificationScopeAccountUnbind,
			"context":  map[string]any{"provider_id": f.googleProvider.Id},
		},
		map[string]string{"Authorization": pwlessBearer},
		"code_unbind_verify_1",
		mockOAuthProfile{Sub: "google-pwless-01", Name: "Passwordless Sub"},
	)
	require.Equal(t, http.StatusFound, cbUnbindVerify1.Code)
	exUnbindVerify1 := f.doJSONWithCookie(http.MethodPost, "alice.28.al", "/api/agent/oauth/exchange",
		map[string]any{"ticket": unbindTicket1},
		map[string]string{"Origin": "https://alice.28.al", "Authorization": pwlessBearer},
		unbindCookie1,
	)
	require.Equal(t, http.StatusOK, exUnbindVerify1.Code)
	var unbindProof1 struct {
		Data struct {
			Proof service.SecurityProof `json:"proof"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(exUnbindVerify1.Body.Bytes(), &unbindProof1))

	unbindFailRec := f.doJSON(http.MethodDelete, "alice.28.al", "/api/user/oauth/bindings/"+strconv.Itoa(f.googleProvider.Id), nil, map[string]string{
		"Authorization":    pwlessBearer,
		"X-Security-Proof": unbindProof1.Data.Proof.ProofToken,
	})
	assert.Contains(t, unbindFailRec.Body.String(), "LAST_LOGIN_METHOD")

	// Set password using the minted OAuth SecurityProof!
	setPwRec := f.doJSON(http.MethodPut, "alice.28.al", "/api/user/self",
		map[string]any{"password": "NewPassword123!"},
		map[string]string{
			"Authorization":    pwlessBearer,
			"X-Security-Proof": verifyExResp.Data.Proof.ProofToken,
		},
	)
	require.Equal(t, http.StatusOK, setPwRec.Code, setPwRec.Body.String())

	// Re-issue session after password change (auth_version incremented), verify with password, and unbind Google!
	updatedUser, err := model.GetUserById(regLoginResp.Data.User.Id, true)
	require.NoError(t, err)
	require.NotEmpty(t, updatedUser.Password)
	newBearer, _ := f.issueSessionBearer(t, updatedUser)

	pwUnbindVerify := f.doJSON(http.MethodPost, "alice.28.al", "/api/verify", map[string]any{
		"method":   "password",
		"scope":    service.VerificationScopeAccountUnbind,
		"context":  map[string]any{"provider_id": f.googleProvider.Id},
		"password": "NewPassword123!",
	}, map[string]string{"Authorization": newBearer})
	require.Equal(t, http.StatusOK, pwUnbindVerify.Code, pwUnbindVerify.Body.String())
	require.NoError(t, common.Unmarshal(pwUnbindVerify.Body.Bytes(), &proofResp))

	unbindOkRec := f.doJSON(http.MethodDelete, "alice.28.al", "/api/user/oauth/bindings/"+strconv.Itoa(f.googleProvider.Id), nil, map[string]string{
		"Authorization":    newBearer,
		"X-Security-Proof": proofResp.Data.ProofToken,
	})
	require.Equal(t, http.StatusOK, unbindOkRec.Code, unbindOkRec.Body.String())
	assert.False(t, model.IsProviderUserIdTaken(f.googleProvider.Id, "google-pwless-01"))
}

// P0-1 Regression: Cross-user OAuth account-linking CSRF leaves user_oauth_bindings untouched.
func TestAgentOAuthBindCSRFNoMutationBeforeExchange(t *testing.T) {
	f := setupAgentOAuthFixture(t)

	attacker, _, _, err := model.CreateAgentSubUserTx(model.CreateAgentSubUserParams{
		AgentID: f.aliceAgent.ID, Username: "attacker_sub", Password: "AttackerPass123!", Email: "attacker@28.al",
	})
	require.NoError(t, err)
	attackerBearer, _ := f.issueSessionBearer(t, attacker)

	// Attacker starts bind flow on their own account.
	proofRec := f.doJSON(http.MethodPost, "alice.28.al", "/api/verify", map[string]any{
		"method":   "password",
		"scope":    service.VerificationScopeAccountBind,
		"context":  map[string]any{"provider": "google"},
		"password": "AttackerPass123!",
	}, map[string]string{"Authorization": attackerBearer})
	require.Equal(t, http.StatusOK, proofRec.Code)
	var proofResp struct {
		Data service.SecurityProof `json:"data"`
	}
	require.NoError(t, common.Unmarshal(proofRec.Body.Bytes(), &proofResp))

	// Victim is tricked into completing attacker's authorization_url on Google -> /callback runs.
	_, _, cbRec, stolenTicket, attackerCookie := f.startAndCallback(
		t,
		"alice.28.al",
		map[string]any{"provider": "google", "intent": "bind"},
		map[string]string{
			"Authorization":    attackerBearer,
			"X-Security-Proof": proofResp.Data.ProofToken,
		},
		"code_bind_csrf_victim",
		mockOAuthProfile{Sub: "google-victim-csrf-sub", Name: "Victim"},
	)
	require.Equal(t, http.StatusFound, cbRec.Code)
	require.NotEmpty(t, stolenTicket)

	// Immediately after /callback, user_oauth_bindings MUST remain unmodified.
	assert.False(t, model.IsProviderUserIdTaken(f.googleProvider.Id, "google-victim-csrf-sub"))

	// Victim's browser (no attacker session, no attacker nonce cookie) hits /exchange -> 403 & ticket burned!
	victimExRec := f.doJSON(http.MethodPost, "alice.28.al", "/api/agent/oauth/exchange",
		map[string]any{"ticket": stolenTicket},
		map[string]string{"Origin": "https://alice.28.al"},
	)
	assert.Equal(t, http.StatusForbidden, victimExRec.Code)
	assert.False(t, model.IsProviderUserIdTaken(f.googleProvider.Id, "google-victim-csrf-sub"))

	// Even if attacker later tries to replay the burned ticket with their own session + cookie -> 403 & still unbound!
	attackerReplayRec := f.doJSONWithCookie(http.MethodPost, "alice.28.al", "/api/agent/oauth/exchange",
		map[string]any{"ticket": stolenTicket},
		map[string]string{"Origin": "https://alice.28.al", "Authorization": attackerBearer},
		attackerCookie,
	)
	assert.Equal(t, http.StatusForbidden, attackerReplayRec.Code)
	assert.False(t, model.IsProviderUserIdTaken(f.googleProvider.Id, "google-victim-csrf-sub"))
}

// P1-1 Regression: OAuth Login CSRF without or with wrong browser-binding nonce cookie is rejected & burned.
func TestAgentOAuthLoginCSRFBrowserNonceBinding(t *testing.T) {
	f := setupAgentOAuthFixture(t)
	verified := true

	// 1. Missing browser nonce cookie -> 403 + ticket burned.
	_, _, cbRec1, ticket1, cookie1 := f.startAndCallback(
		t,
		"alice.28.al",
		map[string]any{"provider": "google", "intent": "login"},
		nil,
		"code_login_csrf_1",
		mockOAuthProfile{Sub: "sub-login-csrf-1", Name: "Attacker", Email: "logincsrf1@example.com", EmailVerified: &verified},
	)
	require.Equal(t, http.StatusFound, cbRec1.Code)
	noCookieRec := f.doJSON(http.MethodPost, "alice.28.al", "/api/agent/oauth/exchange",
		map[string]any{"ticket": ticket1},
		map[string]string{"Origin": "https://alice.28.al"},
	)
	assert.Equal(t, http.StatusForbidden, noCookieRec.Code)
	assert.Nil(t, findCookie(noCookieRec, "new_api_refresh"))

	// Ticket was burned by the failed attempt; even with original cookie it cannot be replayed.
	burnedRec := f.doJSONWithCookie(http.MethodPost, "alice.28.al", "/api/agent/oauth/exchange",
		map[string]any{"ticket": ticket1},
		map[string]string{"Origin": "https://alice.28.al"},
		cookie1,
	)
	assert.Equal(t, http.StatusForbidden, burnedRec.Code)

	// 2. Wrong browser nonce cookie -> 403.
	_, _, cbRec2, ticket2, _ := f.startAndCallback(
		t,
		"alice.28.al",
		map[string]any{"provider": "google", "intent": "login"},
		nil,
		"code_login_csrf_2",
		mockOAuthProfile{Sub: "sub-login-csrf-1", Name: "Attacker", Email: "logincsrf1@example.com", EmailVerified: &verified},
	)
	require.Equal(t, http.StatusFound, cbRec2.Code)
	wrongCookieRec := f.doJSONWithCookie(http.MethodPost, "alice.28.al", "/api/agent/oauth/exchange",
		map[string]any{"ticket": ticket2},
		map[string]string{"Origin": "https://alice.28.al"},
		&http.Cookie{Name: service.AgentOAuthBrowserNonceCookie, Value: "wrong-browser-nonce-value"},
	)
	assert.Equal(t, http.StatusForbidden, wrongCookieRec.Code)
	assert.Nil(t, findCookie(wrongCookieRec, "new_api_refresh"))
}

// P1-2 + P2-1 + P2-2 + P2-4 Regression: CJK/emoji UTF-8 displayName truncation, OIDC nonce verification,
// avoiding redundant UserInfo GET when id_token carries email_verified, transient 5xx separation, and scheme/port redirect.
func TestAgentOAuthUTF8DisplayNameNonceAndRedirectHelpers(t *testing.T) {
	f := setupAgentOAuthFixture(t)
	longCJKName := "超级无敌可爱的测试用户🚀🔥🎉🌟✨中文名字超出二十字符"

	// 1. OIDC id_token with mismatched nonce -> rejected with OAUTH_NONCE_MISMATCH!
	_, _, cbBadNonce, badNonceTicket, badNonceCookie := f.startAndCallback(
		t,
		"alice.28.al",
		map[string]any{"provider": "google", "intent": "login"},
		nil,
		"code_bad_nonce",
		mockOAuthProfile{
			Sub:     "sub-bad-nonce",
			Name:    "Nonce User",
			Email:   "badnonce@example.com",
			IDToken: buildMockIDToken(map[string]any{"sub": "sub-bad-nonce", "nonce": "attacker-wrong-nonce", "email_verified": true}),
		},
	)
	require.Equal(t, http.StatusFound, cbBadNonce.Code)
	badNonceEx := f.doJSONWithCookie(http.MethodPost, "alice.28.al", "/api/agent/oauth/exchange",
		map[string]any{"ticket": badNonceTicket},
		map[string]string{"Origin": "https://alice.28.al"},
		badNonceCookie,
	)
	assert.Equal(t, http.StatusForbidden, badNonceEx.Code)
	assert.Contains(t, badNonceEx.Body.String(), "OAUTH_NONCE_MISMATCH")

	// 2. Long CJK+emoji displayName + id_token carrying matching nonce & email_verified=true
	// -> valid UTF-8 <= 20 runes AND only 1 UserInfoEndpoint GET (no redundant fetch!).
	startRec := f.doJSON(http.MethodPost, "alice.28.al", "/api/agent/oauth/start",
		map[string]any{"provider": "google", "intent": "login"}, nil)
	require.Equal(t, http.StatusOK, startRec.Code)
	cjkCookie := findCookie(startRec, service.AgentOAuthBrowserNonceCookie)
	var startResp struct {
		Data struct {
			AuthorizationURL string `json:"authorization_url"`
			State            string `json:"state"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(startRec.Body.Bytes(), &startResp))
	parsedAuth, err := url.Parse(startResp.Data.AuthorizationURL)
	require.NoError(t, err)
	q := parsedAuth.Query()
	f.mockGoogle.registerCode("code_cjk_oidc", q.Get("code_challenge"), mockOAuthProfile{
		Sub:            "sub-cjk-emoji-1",
		Name:           longCJKName,
		Email:          "cjkemoji@example.com",
		IDToken:        buildMockIDToken(map[string]any{"sub": "sub-cjk-emoji-1", "nonce": q.Get("nonce"), "email_verified": true}),
		FailSecondInfo: true, // Fails if a redundant 2nd UserInfo GET is ever made!
	})
	cbReq := httptest.NewRequest(http.MethodGet, "https://new.28.al/api/agent/oauth/callback/google?code=code_cjk_oidc&state="+url.QueryEscape(startResp.Data.State), nil)
	cbReq.Host = "new.28.al"
	cbRec := httptest.NewRecorder()
	f.engine.ServeHTTP(cbRec, cbReq)
	require.Equal(t, http.StatusFound, cbRec.Code)
	locURL, err := url.Parse(cbRec.Header().Get("Location"))
	require.NoError(t, err)
	cjkEx := f.doJSONWithCookie(http.MethodPost, "alice.28.al", "/api/agent/oauth/exchange",
		map[string]any{"ticket": locURL.Query().Get("ticket")},
		map[string]string{"Origin": "https://alice.28.al"},
		cjkCookie,
	)
	require.Equal(t, http.StatusOK, cjkEx.Code, cjkEx.Body.String())

	var cjkLogin struct {
		Data struct {
			User struct {
				Id          int    `json:"id"`
				DisplayName string `json:"display_name"`
			} `json:"user"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(cjkEx.Body.Bytes(), &cjkLogin))
	assert.True(t, utf8.ValidString(cjkLogin.Data.User.DisplayName))
	assert.Equal(t, 20, utf8.RuneCountInString(cjkLogin.Data.User.DisplayName))
	f.mockGoogle.mu.Lock()
	assert.Equal(t, 1, f.mockGoogle.userInfoCalls["tok_code_cjk_oidc"], "should not make redundant UserInfo GET when id_token has email_verified")
	f.mockGoogle.mu.Unlock()

	// 3. Transient 5xx on UserInfo email_verified check returns OAUTH_USERINFO_FAILED, NOT OAUTH_EMAIL_UNVERIFIED!
	_, _, cb5xx, ticket5xx, cookie5xx := f.startAndCallback(
		t,
		"alice.28.al",
		map[string]any{"provider": "google", "intent": "login"},
		nil,
		"code_transient_5xx",
		mockOAuthProfile{
			Sub:            "sub-transient-5xx",
			Name:           "Transient User",
			Email:          "transient@example.com",
			FailSecondInfo: true,
		},
	)
	require.Equal(t, http.StatusFound, cb5xx.Code)
	ex5xx := f.doJSONWithCookie(http.MethodPost, "alice.28.al", "/api/agent/oauth/exchange",
		map[string]any{"ticket": ticket5xx},
		map[string]string{"Origin": "https://alice.28.al"},
		cookie5xx,
	)
	assert.Equal(t, http.StatusBadGateway, ex5xx.Code)
	assert.Contains(t, ex5xx.Body.String(), "OAUTH_USERINFO_FAILED")
	assert.NotContains(t, ex5xx.Body.String(), "OAUTH_EMAIL_UNVERIFIED")

	// 4. P2-4: BuildAgentOAuthCallbackRedirectURL preserves scheme & non-default port from ServerAddress,
	// while host is strictly dbHost.
	origAddr := system_setting.ServerAddress
	t.Cleanup(func() { system_setting.ServerAddress = origAddr })
	system_setting.ServerAddress = "https://new.28.al"
	assert.Equal(t, "https://alice.28.al/oauth/agent-callback?ticket=tk1", service.BuildAgentOAuthCallbackRedirectURL("alice.28.al", "tk1"))
	system_setting.ServerAddress = "https://new.28.al:443"
	assert.Equal(t, "https://alice.28.al/oauth/agent-callback?ticket=tk1", service.BuildAgentOAuthCallbackRedirectURL("alice.28.al", "tk1"))
	system_setting.ServerAddress = "http://new.28.al:18360"
	assert.Equal(t, "http://alice.28.al:18360/oauth/agent-callback?ticket=tk1", service.BuildAgentOAuthCallbackRedirectURL("alice.28.al", "tk1"))
	system_setting.ServerAddress = "http://new.28.al:80"
	assert.Equal(t, "http://alice.28.al/oauth/agent-callback?ticket=tk1", service.BuildAgentOAuthCallbackRedirectURL("alice.28.al", "tk1"))
}

// TestAgentOAuthPostgresCompatibility verifies the entire brokered OAuth flow
// (login, atomic sub-user provisioning with CJK+emoji UTF-8 displayName, bind, verify,
// browser-binding nonce cookie, and Diff_local/Diff_tree==0) against a real
// PostgreSQL instance with PreferSimpleProtocol=true.
func TestAgentOAuthPostgresCompatibility(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN is not configured")
	}
	db, err := gorm.Open(postgres.New(postgres.Config{
		DSN:                  dsn,
		PreferSimpleProtocol: true,
	}), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	f := setupAgentOAuthFixtureWithDB(t, db, common.DatabaseTypePostgreSQL)

	verified := true
	_, _, cbRec, ticket, nonceCookie := f.startAndCallback(
		t,
		"alice.28.al",
		map[string]any{"provider": "google", "intent": "login"},
		nil,
		"pg_code_1",
		mockOAuthProfile{
			Sub:           "pg-google-sub-001",
			Name:          "测试用户PG🚀🔥🎉超长中文昵称截断校验测试",
			Email:         "pgcustomer@example.com",
			EmailVerified: &verified,
		},
	)
	require.Equal(t, http.StatusFound, cbRec.Code)
	require.NotEmpty(t, ticket)

	exRec := f.doJSONWithCookie(http.MethodPost, "alice.28.al", "/api/agent/oauth/exchange",
		map[string]any{"ticket": ticket},
		map[string]string{"Origin": "https://alice.28.al"},
		nonceCookie,
	)
	require.Equal(t, http.StatusOK, exRec.Code, exRec.Body.String())

	var loginResp struct {
		Success bool `json:"success"`
		Data    struct {
			AccessToken string `json:"access_token"`
			User        struct {
				Id          int    `json:"id"`
				DisplayName string `json:"display_name"`
				Quota       int    `json:"quota"`
			} `json:"user"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(exRec.Body.Bytes(), &loginResp))
	require.True(t, loginResp.Success)
	assert.Equal(t, 50000, loginResp.Data.User.Quota)
	assert.True(t, utf8.ValidString(loginResp.Data.User.DisplayName))
	assert.Equal(t, 20, utf8.RuneCountInString(loginResp.Data.User.DisplayName))

	// Step-up verify on PostgreSQL.
	bearer := "Bearer " + loginResp.Data.AccessToken
	_, _, cbVerify, verifyTicket, verifyCookie := f.startAndCallback(
		t,
		"alice.28.al",
		map[string]any{"provider": "google", "intent": "verify", "scope": service.VerificationScopePasswordSet},
		map[string]string{"Authorization": bearer},
		"pg_code_verify",
		mockOAuthProfile{Sub: "pg-google-sub-001", Name: "PG Google Customer"},
	)
	require.Equal(t, http.StatusFound, cbVerify.Code)
	exVerify := f.doJSONWithCookie(http.MethodPost, "alice.28.al", "/api/agent/oauth/exchange",
		map[string]any{"ticket": verifyTicket},
		map[string]string{"Origin": "https://alice.28.al", "Authorization": bearer},
		verifyCookie,
	)
	require.Equal(t, http.StatusOK, exVerify.Code, exVerify.Body.String())
	assert.Contains(t, exVerify.Body.String(), `"proof_token"`)

	// Reconciliation invariants on PostgreSQL.
	localRec, err := service.ReconcileAgent(f.aliceAgent.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(0), localRec.Diff)
	treeRec, err := service.ReconcileAgentTree(f.aliceAgent.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(0), treeRec.Diff)
}
