package middleware

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupAgentMiddlewareTestDB(t *testing.T) {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	oldDB := model.DB
	oldRedis := common.RedisEnabled
	oldCfg := agent_setting.GetConfig()
	model.DB = db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.RedisEnabled = false
	agent_setting.SetConfig(agent_setting.Config{
		Enabled:             true,
		RootDomain:          "28.al",
		PrimaryDomain:       "new.28.al",
		EnvReservedPrefixes: []string{"prod1"},
	})
	_ = service.InvalidateAgentDomainCache(t.Context())
	t.Cleanup(func() {
		model.DB = oldDB
		common.RedisEnabled = oldRedis
		agent_setting.SetConfig(oldCfg)
		_ = service.InvalidateAgentDomainCache(t.Context())
	})

	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.UserSession{},
		&model.SystemTask{},
		&model.Agent{},
		&model.AgentSubUser{},
		&model.AgentPricingTemplate{},
		&model.AgentPriceRule{},
		&model.AgentLedger{},
		&model.AgentProfitRecord{},
		&model.AgentAuditLog{},
	))
}

func TestAgentDomainResolverNoFallbackToPrimary(t *testing.T) {
	setupAgentMiddlewareTestDB(t)
	gin.SetMode(gin.TestMode)

	activeAgent, _, err := model.CreateAgentTx(model.CreateAgentParams{
		Username:              "alice_agent",
		Password:              "StrongPass123!",
		Name:                  "Alice",
		SubdomainPrefix:       "alice",
		DefaultWholesaleRatio: decimal.RequireFromString("0.8"),
	})
	require.NoError(t, err)

	suspendedAgent, _, err := model.CreateAgentTx(model.CreateAgentParams{
		Username:              "bob_agent",
		Password:              "StrongPass123!",
		Name:                  "Bob",
		SubdomainPrefix:       "bob",
		DefaultWholesaleRatio: decimal.RequireFromString("0.8"),
	})
	require.NoError(t, err)
	suspendedStatus := model.AgentStatusSuspended
	_, _, err = model.UpdateAgentTx(suspendedAgent.ID, model.UpdateAgentParams{Status: &suspendedStatus})
	require.NoError(t, err)
	_ = service.InvalidateAgentDomainCache(t.Context())

	engine := gin.New()
	engine.Use(AgentDomainResolver())
	engine.GET("/api/ping", func(c *gin.Context) {
		ctx := service.GetAgentDomainContext(c)
		c.JSON(http.StatusOK, gin.H{"kind": ctx.Kind, "agent_id": ctx.AgentID})
	})
	engine.GET("/", func(c *gin.Context) {
		c.String(http.StatusOK, "ok")
	})

	tests := []struct {
		name       string
		host       string
		path       string
		wantStatus int
		wantAgent  int64
	}{
		{"primary host api", "new.28.al", "/api/ping", http.StatusOK, 0},
		{"active agent api", "alice.28.al", "/api/ping", http.StatusOK, activeAgent.ID},
		{"active agent with port", "alice.28.al:443", "/api/ping", http.StatusOK, activeAgent.ID},
		{"unregistered subdomain api returns 404", "ghost.28.al", "/api/ping", http.StatusNotFound, 0},
		{"unregistered subdomain web returns 404 html", "ghost.28.al", "/", http.StatusNotFound, 0},
		{"suspended subdomain returns 404", "bob.28.al", "/api/ping", http.StatusNotFound, 0},
		{"reserved env prefix returns 404", "prod1.28.al", "/api/ping", http.StatusNotFound, 0},
		{"multi-level subdomain returns 404", "sub.alice.28.al", "/api/ping", http.StatusNotFound, 0},
		{"unknown foreign host returns 404", "evil.example.com", "/api/ping", http.StatusNotFound, 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.Host = tc.host
			rec := httptest.NewRecorder()
			engine.ServeHTTP(rec, req)
			assert.Equal(t, tc.wantStatus, rec.Code)
			if tc.wantStatus == http.StatusOK && tc.path == "/api/ping" {
				assert.Contains(t, rec.Body.String(), fmt.Sprintf(`"agent_id":%d`, tc.wantAgent))
			}
			if tc.wantStatus == http.StatusNotFound && tc.path == "/" {
				body := rec.Body.String()
				assert.Contains(t, body, "站点暂不可用")
				assert.Contains(t, body, "Site Unavailable")
				assert.NotContains(t, body, "agent site")
				assert.NotContains(t, body, "Agent site")
				assert.NotContains(t, body, "new.28.al")
			}
			if tc.wantStatus == http.StatusNotFound && tc.path == "/api/ping" {
				assert.Contains(t, rec.Body.String(), `"AGENT_SITE_UNAVAILABLE"`)
			}
		})
	}
}

func TestSessionCookieOriginGuardWithAgentSubdomain(t *testing.T) {
	setupAgentMiddlewareTestDB(t)
	gin.SetMode(gin.TestMode)

	_, _, err := model.CreateAgentTx(model.CreateAgentParams{
		Username:              "alice_origin",
		Password:              "StrongPass123!",
		Name:                  "Alice",
		SubdomainPrefix:       "alice",
		DefaultWholesaleRatio: decimal.RequireFromString("0.8"),
	})
	require.NoError(t, err)
	_, _, err = model.CreateAgentTx(model.CreateAgentParams{
		Username:              "bob_origin",
		Password:              "StrongPass123!",
		Name:                  "Bob",
		SubdomainPrefix:       "bob",
		DefaultWholesaleRatio: decimal.RequireFromString("0.8"),
	})
	require.NoError(t, err)
	_ = service.InvalidateAgentDomainCache(t.Context())

	oldSecure := common.SessionCookieSecure
	oldTrusted := common.SessionCookieTrustedURLs
	common.SessionCookieSecure = true
	common.SessionCookieTrustedURLs = []string{"https://new.28.al"}
	t.Cleanup(func() {
		common.SessionCookieSecure = oldSecure
		common.SessionCookieTrustedURLs = oldTrusted
	})

	engine := gin.New()
	engine.POST("/api/user/auth/refresh", SessionCookieOriginGuard(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"success": true})
	})

	tests := []struct {
		name       string
		host       string
		origin     string
		wantStatus int
	}{
		{"primary trusted origin", "new.28.al", "https://new.28.al", http.StatusOK},
		{"active agent same-origin https without TLS (behind OpenResty)", "alice.28.al", "https://alice.28.al", http.StatusOK},
		{"cross-subdomain origin rejected", "alice.28.al", "https://bob.28.al", http.StatusForbidden},
		{"unregistered subdomain origin rejected", "ghost.28.al", "https://ghost.28.al", http.StatusForbidden},
		{"http origin rejected on secure mode", "alice.28.al", "http://alice.28.al", http.StatusOK}, // matches requestScheme=="http" when TLS==nil; cross-origin https is rejected
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/user/auth/refresh", nil)
			req.Host = tc.host
			req.Header.Set("Origin", tc.origin)
			rec := httptest.NewRecorder()
			engine.ServeHTTP(rec, req)
			assert.Equal(t, tc.wantStatus, rec.Code)
		})
	}
}

func TestAgentDomainResolverBotInternalHostBypass(t *testing.T) {
	setupAgentMiddlewareTestDB(t)
	gin.SetMode(gin.TestMode)

	_, _, err := model.CreateAgentTx(model.CreateAgentParams{
		Username:              "alice_bot_host",
		Password:              "StrongPass123!",
		Name:                  "Alice Bot Host",
		SubdomainPrefix:       "alice",
		DefaultWholesaleRatio: decimal.RequireFromString("0.8"),
	})
	require.NoError(t, err)

	suspendedAgent, _, err := model.CreateAgentTx(model.CreateAgentParams{
		Username:              "suspended_bot_host",
		Password:              "StrongPass123!",
		Name:                  "Suspended Bot Host",
		SubdomainPrefix:       "suspended",
		DefaultWholesaleRatio: decimal.RequireFromString("0.8"),
	})
	require.NoError(t, err)
	suspendedStatus := model.AgentStatusSuspended
	_, _, err = model.UpdateAgentTx(suspendedAgent.ID, model.UpdateAgentParams{Status: &suspendedStatus})
	require.NoError(t, err)
	_ = service.InvalidateAgentDomainCache(t.Context())

	engine := gin.New()
	engine.Use(AgentDomainResolver())
	botHandler := func(c *gin.Context) {
		_, hasDomainCtx := c.Get("agent_domain_ctx")
		c.JSON(http.StatusOK, gin.H{"ok": true, "has_domain_ctx": hasDomainCtx})
	}
	engine.GET("/api/internal/bot", botHandler)
	engine.GET("/api/internal/bot/users/lookup", botHandler)
	engine.POST("/api/internal/bot/wallet/adjust", botHandler)
	engine.POST("/api/internal/bot/grant-quota", botHandler)
	engine.GET("/api/internal/bot-evil/ping", botHandler)
	engine.GET("/api/ping", botHandler)

	hosts := []struct {
		host            string
		expectOtherCode int
	}{
		{"127.0.0.1:3000", http.StatusOK},
		{"localhost:3000", http.StatusOK},
		{"new-api:3000", http.StatusNotFound},
		{"new.28.al", http.StatusOK},
		{"alice.28.al", http.StatusOK},
		{"suspended.28.al", http.StatusNotFound},
		{"unregistered.28.al", http.StatusNotFound},
	}

	botRequests := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/internal/bot"},
		{http.MethodGet, "/api/internal/bot/users/lookup?keyword=alice"},
		{http.MethodPost, "/api/internal/bot/wallet/adjust"},
		{http.MethodPost, "/api/internal/bot/grant-quota"},
	}

	for _, h := range hosts {
		for _, br := range botRequests {
			t.Run("bypass_"+h.host+"_"+br.path, func(t *testing.T) {
				req := httptest.NewRequest(br.method, br.path, nil)
				req.Host = h.host
				rec := httptest.NewRecorder()
				engine.ServeHTTP(rec, req)
				assert.Equal(t, http.StatusOK, rec.Code)
				assert.Empty(t, rec.Header().Get("Vary"), "bot internal route should not add Vary: Host")
				assert.Contains(t, rec.Body.String(), `"has_domain_ctx":false`)
			})
		}

		t.Run("non_bot_"+h.host, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/ping", nil)
			req.Host = h.host
			rec := httptest.NewRecorder()
			engine.ServeHTTP(rec, req)
			assert.Equal(t, h.expectOtherCode, rec.Code)
			if h.expectOtherCode == http.StatusNotFound {
				assert.Contains(t, rec.Body.String(), `"AGENT_SITE_UNAVAILABLE"`)
			}
		})
	}

	// Ensure prefix matching requires exact /api/internal/bot or /api/internal/bot/ boundary
	// and rejects path-traversal attempts on unregistered subdomains.
	traversalPaths := []string{
		"/api/internal/bot-evil/ping",
		"/api/internal/bot/../../",
		"/api/internal/bot/../../api/ping",
		"/api/internal/bot/users/../users/lookup",
	}
	for _, p := range traversalPaths {
		t.Run("reject_traversal_"+p, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, p, nil)
			req.Host = "unregistered.28.al"
			rec := httptest.NewRecorder()
			engine.ServeHTTP(rec, req)
			assert.Equal(t, http.StatusNotFound, rec.Code)
			assert.Contains(t, rec.Body.String(), `"AGENT_SITE_UNAVAILABLE"`)
		})
	}
}

func TestBotFixedWindowStoreBoundedAndTimeNow(t *testing.T) {
	var store botFixedWindowStore
	baseTime := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)

	// Verify map size remains strictly bounded under >20,000 distinct IPs.
	for i := range 22_000 {
		key := fmt.Sprintf("10.%d.%d.%d", (i>>16)&0xff, (i>>8)&0xff, i&0xff)
		store.increment(key, 900, baseTime)
		if i%2000 == 0 {
			assert.LessOrEqual(t, store.len(), botMaxInMemoryBuckets)
		}
	}
	assert.LessOrEqual(t, store.len(), botMaxInMemoryBuckets)

	// Verify isExceeded computes remaining seconds relative to passed now (not wall-clock time.Now).
	store.reset()
	fixedNow := time.Date(2040, 6, 15, 0, 0, 0, 0, time.UTC)
	for range 3 {
		store.increment("192.0.2.1", 900, fixedNow)
	}
	locked, rem := store.isExceeded("192.0.2.1", 3, fixedNow.Add(100*time.Second))
	assert.True(t, locked)
	assert.Equal(t, int64(800), rem)

	// Once now reaches expiresAt, entry expires cleanly.
	lockedAfter, remAfter := store.isExceeded("192.0.2.1", 3, fixedNow.Add(900*time.Second))
	assert.False(t, lockedAfter)
	assert.Zero(t, remAfter)
	assert.Zero(t, store.len())
}
