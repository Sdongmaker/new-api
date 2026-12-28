package controller

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

const testBotSecret = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func setupBotInternalControllerTest(t *testing.T) (*gin.Engine, *gorm.DB) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	oldDB := model.DB
	oldLogDB := model.LOG_DB
	oldRedis := common.RedisEnabled
	oldMainType := common.MainDatabaseType()
	oldLogType := common.LogDatabaseType()
	oldAgentCfg := agent_setting.GetConfig()

	model.DB = db
	model.LOG_DB = db
	common.RedisEnabled = false
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.SetLogDatabaseType(common.DatabaseTypeSQLite)
	model.InitAgentDialectCols()
	agent_setting.SetConfig(agent_setting.Config{
		Enabled:          true,
		RootDomain:       "28.al",
		PrimaryDomain:    "new.28.al",
		SelfApplyEnabled: true,
	})

	t.Setenv("BOT_INTERNAL_SECRET", testBotSecret)
	t.Setenv("BOT_INTERNAL_ALLOWED_IPS", "")
	t.Setenv("BOT_INTERNAL_RATE_LIMIT_PER_MIN", "300")
	t.Setenv("BOT_INTERNAL_AUTH_FAIL_LIMIT", "10")
	agent_setting.ReloadBotInternalConfigForTest()
	middleware.ResetBotInternalRateLimitersForTest()

	t.Cleanup(func() {
		model.DB = oldDB
		model.LOG_DB = oldLogDB
		common.RedisEnabled = oldRedis
		common.SetMainDatabaseType(oldMainType)
		common.SetLogDatabaseType(oldLogType)
		model.InitAgentDialectCols()
		agent_setting.SetConfig(oldAgentCfg)
		agent_setting.ReloadBotInternalConfigForTest()
		middleware.ResetBotInternalRateLimitersForTest()
	})

	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.UserSession{},
		&model.UserAccessToken{},
		&model.SystemTask{},
		&model.Log{},
		&model.AuditLog{},
		&model.Agent{},
		&model.AgentSubUser{},
		&model.AgentPricingTemplate{},
		&model.AgentPriceRule{},
		&model.AgentLedger{},
		&model.AgentProfitRecord{},
		&model.AgentAuditLog{},
		&model.AgentApplication{},
		&model.BotInternalQuotaOp{},
	))

	engine := gin.New()
	engine.Use(middleware.AgentDomainResolver())

	botGroup := engine.Group("/api/internal/bot")
	botGroup.Use(
		middleware.RouteTag("bot_internal"),
		middleware.DisableCache(),
		middleware.BodyStorageCleanup(),
		middleware.BotInternalAuth(),
	)
	{
		botGroup.GET("/users/lookup", BotInternalLookupUsers)
		botGroup.POST("/wallet/adjust", BotInternalAdjustWallet)
		botGroup.POST("/grant-quota", BotInternalGrantQuota)
	}

	// Mount panel routes alongside bot routes to verify strict bidirectional auth isolation.
	engine.GET("/api/user/self", middleware.UserAuth(), GetSelf)
	engine.GET("/api/admin/agents", middleware.AdminAuth(), AdminListAgents)

	return engine, db
}

func doBotRequest(t *testing.T, engine *gin.Engine, method, path string, body any, headers map[string]string, remoteAddr string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		switch typed := body.(type) {
		case string:
			buf.WriteString(typed)
		case []byte:
			buf.Write(typed)
		default:
			raw, err := common.Marshal(body)
			require.NoError(t, err)
			buf.Write(raw)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Host = "new-api:3000"
	if remoteAddr != "" {
		req.RemoteAddr = remoteAddr
	} else {
		req.RemoteAddr = "127.0.0.1:12345"
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec
}

func decodeJSONMap(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &out), "raw body: %s", rec.Body.String())
	return out
}

func TestBotInternalAuthAndSecurityMatrix(t *testing.T) {
	engine, db := setupBotInternalControllerTest(t)

	rootUser := model.User{
		Username:    "root_iso",
		Password:    "StrongPass123!",
		Role:        common.RoleRootUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AuthVersion: 1,
		AffCode:     common.GetRandomString(6),
	}
	require.NoError(t, db.Create(&rootUser).Error)

	t.Run("503_when_secret_unset_or_short", func(t *testing.T) {
		t.Setenv("BOT_INTERNAL_SECRET", "")
		agent_setting.ReloadBotInternalConfigForTest()
		rec := doBotRequest(t, engine, http.MethodGet, "/api/internal/bot/users/lookup?keyword=alice", nil, map[string]string{
			"X-Bot-Secret": testBotSecret,
		}, "")
		assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
		assert.Equal(t, "BOT_INTERNAL_DISABLED", decodeJSONMap(t, rec)["code"])

		t.Setenv("BOT_INTERNAL_SECRET", strings.Repeat("a", 31))
		agent_setting.ReloadBotInternalConfigForTest()
		recShort := doBotRequest(t, engine, http.MethodGet, "/api/internal/bot/users/lookup?keyword=alice", nil, map[string]string{
			"X-Bot-Secret": strings.Repeat("a", 31),
		}, "")
		assert.Equal(t, http.StatusServiceUnavailable, recShort.Code)
		assert.Equal(t, "BOT_INTERNAL_DISABLED", decodeJSONMap(t, recShort)["code"])

		t.Setenv("BOT_INTERNAL_SECRET", testBotSecret)
		agent_setting.ReloadBotInternalConfigForTest()
	})

	t.Run("401_missing_wrong_or_query_secret", func(t *testing.T) {
		middleware.ResetBotInternalRateLimitersForTest()

		recMissing := doBotRequest(t, engine, http.MethodGet, "/api/internal/bot/users/lookup?keyword=alice", nil, nil, "10.0.0.11:1000")
		assert.Equal(t, http.StatusUnauthorized, recMissing.Code)
		assert.Equal(t, "BOT_UNAUTHORIZED", decodeJSONMap(t, recMissing)["code"])

		recWrong := doBotRequest(t, engine, http.MethodGet, "/api/internal/bot/users/lookup?keyword=alice", nil, map[string]string{
			"X-Bot-Secret": "wrong-secret-value-that-does-not-match",
		}, "10.0.0.12:1000")
		assert.Equal(t, http.StatusUnauthorized, recWrong.Code)
		assert.Equal(t, "BOT_UNAUTHORIZED", decodeJSONMap(t, recWrong)["code"])

		// Passing secret in query string must NEVER authenticate.
		recQuery := doBotRequest(t, engine, http.MethodGet, "/api/internal/bot/users/lookup?keyword=alice&X-Bot-Secret="+testBotSecret+"&secret="+testBotSecret, nil, nil, "10.0.0.13:1000")
		assert.Equal(t, http.StatusUnauthorized, recQuery.Code)
		assert.Equal(t, "BOT_UNAUTHORIZED", decodeJSONMap(t, recQuery)["code"])
	})

	t.Run("403_ip_allowlist_and_fail_closed_malformed", func(t *testing.T) {
		middleware.ResetBotInternalRateLimitersForTest()
		t.Setenv("BOT_INTERNAL_ALLOWED_IPS", "127.0.0.1,10.20.0.0/16")
		agent_setting.ReloadBotInternalConfigForTest()

		recOK1 := doBotRequest(t, engine, http.MethodGet, "/api/internal/bot/users/lookup?keyword=nobody", nil, map[string]string{
			"X-Bot-Secret": testBotSecret,
		}, "127.0.0.1:4000")
		assert.Equal(t, http.StatusOK, recOK1.Code)

		recOK2 := doBotRequest(t, engine, http.MethodGet, "/api/internal/bot/users/lookup?keyword=nobody", nil, map[string]string{
			"X-Bot-Secret": testBotSecret,
		}, "10.20.30.40:4000")
		assert.Equal(t, http.StatusOK, recOK2.Code)

		recDeny := doBotRequest(t, engine, http.MethodGet, "/api/internal/bot/users/lookup?keyword=nobody", nil, map[string]string{
			"X-Bot-Secret": testBotSecret,
		}, "192.168.1.99:4000")
		assert.Equal(t, http.StatusForbidden, recDeny.Code)
		assert.Equal(t, "BOT_IP_FORBIDDEN", decodeJSONMap(t, recDeny)["code"])

		// Malformed CIDR entry must fail-closed!
		t.Setenv("BOT_INTERNAL_ALLOWED_IPS", "127.0.0.1,not-a-valid-cidr")
		agent_setting.ReloadBotInternalConfigForTest()
		recMalformed := doBotRequest(t, engine, http.MethodGet, "/api/internal/bot/users/lookup?keyword=nobody", nil, map[string]string{
			"X-Bot-Secret": testBotSecret,
		}, "127.0.0.1:4000")
		assert.Equal(t, http.StatusForbidden, recMalformed.Code)
		assert.Equal(t, "BOT_IP_FORBIDDEN", decodeJSONMap(t, recMalformed)["code"])

		t.Setenv("BOT_INTERNAL_ALLOWED_IPS", "")
		agent_setting.ReloadBotInternalConfigForTest()
	})

	t.Run("429_brute_force_lockout_and_post_auth_rate_limit", func(t *testing.T) {
		middleware.ResetBotInternalRateLimitersForTest()
		t.Setenv("BOT_INTERNAL_AUTH_FAIL_LIMIT", "3")
		t.Setenv("BOT_INTERNAL_RATE_LIMIT_PER_MIN", "3")
		agent_setting.ReloadBotInternalConfigForTest()

		// 3 wrong secret attempts -> 401; 4th attempt (even with valid secret!) -> 429 + Retry-After.
		attackerIP := "10.99.0.1:5000"
		for range 3 {
			rec := doBotRequest(t, engine, http.MethodGet, "/api/internal/bot/users/lookup?keyword=nobody", nil, map[string]string{
				"X-Bot-Secret": "bad-secret",
			}, attackerIP)
			assert.Equal(t, http.StatusUnauthorized, rec.Code)
		}
		recLocked := doBotRequest(t, engine, http.MethodGet, "/api/internal/bot/users/lookup?keyword=nobody", nil, map[string]string{
			"X-Bot-Secret": testBotSecret,
		}, attackerIP)
		assert.Equal(t, http.StatusTooManyRequests, recLocked.Code)
		assert.Equal(t, "RATE_LIMITED", decodeJSONMap(t, recLocked)["code"])
		assert.NotEmpty(t, recLocked.Header().Get("Retry-After"))

		// Separate legit IP hits post-auth rate limit after 3 requests.
		legitIP := "10.99.0.2:5000"
		for range 3 {
			rec := doBotRequest(t, engine, http.MethodGet, "/api/internal/bot/users/lookup?keyword=nobody", nil, map[string]string{
				"X-Bot-Secret": testBotSecret,
			}, legitIP)
			assert.Equal(t, http.StatusOK, rec.Code)
		}
		recLimited := doBotRequest(t, engine, http.MethodGet, "/api/internal/bot/users/lookup?keyword=nobody", nil, map[string]string{
			"X-Bot-Secret": testBotSecret,
		}, legitIP)
		assert.Equal(t, http.StatusTooManyRequests, recLimited.Code)
		assert.Equal(t, "RATE_LIMITED", decodeJSONMap(t, recLimited)["code"])
		assert.NotEmpty(t, recLimited.Header().Get("Retry-After"))

		t.Setenv("BOT_INTERNAL_AUTH_FAIL_LIMIT", "10")
		t.Setenv("BOT_INTERNAL_RATE_LIMIT_PER_MIN", "300")
		agent_setting.ReloadBotInternalConfigForTest()
		middleware.ResetBotInternalRateLimitersForTest()
	})

	t.Run("413_oversize_body_content_length_and_chunked", func(t *testing.T) {
		oversized := fmt.Sprintf(`{"user_id":1,"action":"grant","quota":1,"idempotency_key":"oversize_key_01","remark":"%s"}`, strings.Repeat("x", 70*1024))
		recCL := doBotRequest(t, engine, http.MethodPost, "/api/internal/bot/wallet/adjust", oversized, map[string]string{
			"X-Bot-Secret": testBotSecret,
		}, "127.0.0.1:4130")
		assert.Equal(t, http.StatusRequestEntityTooLarge, recCL.Code)
		assert.Equal(t, "BODY_TOO_LARGE", decodeJSONMap(t, recCL)["code"])

		// Chunked / unknown ContentLength (-1) must still be caught by http.MaxBytesReader.
		reqChunked := httptest.NewRequest(http.MethodPost, "/api/internal/bot/wallet/adjust", strings.NewReader(oversized))
		reqChunked.ContentLength = -1
		reqChunked.Host = "new-api:3000"
		reqChunked.RemoteAddr = "127.0.0.1:4131"
		reqChunked.Header.Set("Content-Type", "application/json")
		reqChunked.Header.Set("X-Bot-Secret", testBotSecret)
		recChunked := httptest.NewRecorder()
		engine.ServeHTTP(recChunked, reqChunked)
		assert.Equal(t, http.StatusRequestEntityTooLarge, recChunked.Code)
		assert.Equal(t, "BODY_TOO_LARGE", decodeJSONMap(t, recChunked)["code"])
	})

	t.Run("bidirectional_auth_isolation", func(t *testing.T) {
		// 1. Valid PAT / Authorization header cannot access /api/internal/bot/* without X-Bot-Secret.
		recBotWithBearer := doBotRequest(t, engine, http.MethodGet, "/api/internal/bot/users/lookup?keyword=root_iso", nil, map[string]string{
			"Authorization": "Bearer fake-pat-token-value",
			"New-Api-User":  fmt.Sprintf("%d", rootUser.Id),
			"Cookie":        "session=fake-session-cookie",
		}, "127.0.0.1:5100")
		assert.Equal(t, http.StatusUnauthorized, recBotWithBearer.Code)
		assert.Equal(t, "BOT_UNAUTHORIZED", decodeJSONMap(t, recBotWithBearer)["code"])

		// 2. Valid X-Bot-Secret cannot access /api/user/self or /api/admin/agents on primary host.
		reqSelf := httptest.NewRequest(http.MethodGet, "/api/user/self", nil)
		reqSelf.Host = "new.28.al"
		reqSelf.RemoteAddr = "127.0.0.1:5101"
		reqSelf.Header.Set("X-Bot-Secret", testBotSecret)
		recSelf := httptest.NewRecorder()
		engine.ServeHTTP(recSelf, reqSelf)
		assert.Equal(t, http.StatusUnauthorized, recSelf.Code)

		reqAdmin := httptest.NewRequest(http.MethodGet, "/api/admin/agents", nil)
		reqAdmin.Host = "new.28.al"
		reqAdmin.RemoteAddr = "127.0.0.1:5102"
		reqAdmin.Header.Set("X-Bot-Secret", testBotSecret)
		recAdmin := httptest.NewRecorder()
		engine.ServeHTTP(recAdmin, reqAdmin)
		assert.Equal(t, http.StatusUnauthorized, recAdmin.Code)
	})

	t.Run("redis_backed_lockout_and_rate_limit", func(t *testing.T) {
		mr := miniredis.RunT(t)
		oldRedis := common.RedisEnabled
		oldRDB := common.RDB
		common.RedisEnabled = true
		common.RDB = redis.NewClient(&redis.Options{Addr: mr.Addr()})
		t.Cleanup(func() {
			_ = common.RDB.Close()
			common.RedisEnabled = oldRedis
			common.RDB = oldRDB
		})

		t.Setenv("BOT_INTERNAL_AUTH_FAIL_LIMIT", "2")
		t.Setenv("BOT_INTERNAL_RATE_LIMIT_PER_MIN", "2")
		agent_setting.ReloadBotInternalConfigForTest()
		t.Cleanup(func() {
			t.Setenv("BOT_INTERNAL_AUTH_FAIL_LIMIT", "10")
			t.Setenv("BOT_INTERNAL_RATE_LIMIT_PER_MIN", "300")
			agent_setting.ReloadBotInternalConfigForTest()
		})

		for range 2 {
			rec := doBotRequest(t, engine, http.MethodGet, "/api/internal/bot/users/lookup?keyword=nobody", nil, map[string]string{
				"X-Bot-Secret": "bad-redis-secret",
			}, "10.88.0.1:1000")
			assert.Equal(t, http.StatusUnauthorized, rec.Code)
		}
		recLocked := doBotRequest(t, engine, http.MethodGet, "/api/internal/bot/users/lookup?keyword=nobody", nil, map[string]string{
			"X-Bot-Secret": testBotSecret,
		}, "10.88.0.1:1000")
		assert.Equal(t, http.StatusTooManyRequests, recLocked.Code)
		assert.Equal(t, "RATE_LIMITED", decodeJSONMap(t, recLocked)["code"])
		assert.NotEmpty(t, recLocked.Header().Get("Retry-After"))

		for range 2 {
			rec := doBotRequest(t, engine, http.MethodGet, "/api/internal/bot/users/lookup?keyword=nobody", nil, map[string]string{
				"X-Bot-Secret": testBotSecret,
			}, "10.88.0.2:1000")
			assert.Equal(t, http.StatusOK, rec.Code)
		}
		recRL := doBotRequest(t, engine, http.MethodGet, "/api/internal/bot/users/lookup?keyword=nobody", nil, map[string]string{
			"X-Bot-Secret": testBotSecret,
		}, "10.88.0.2:1000")
		assert.Equal(t, http.StatusTooManyRequests, recRL.Code)
		assert.Equal(t, "RATE_LIMITED", decodeJSONMap(t, recRL)["code"])
		assert.NotEmpty(t, recRL.Header().Get("Retry-After"))
	})
}

func TestBotInternalLookupMatrix(t *testing.T) {
	engine, db := setupBotInternalControllerTest(t)
	authHdr := map[string]string{"X-Bot-Secret": testBotSecret}

	// 1. Admin & Root
	adminUser := model.User{
		Username: "admin_lookup", Password: "StrongPass123!", Email: "admin_lookup@example.com",
		Role: common.RoleAdminUser, Status: common.UserStatusEnabled, Group: "default", Quota: 100, AffCode: common.GetRandomString(6),
	}
	require.NoError(t, db.Create(&adminUser).Error)

	// 2. Active main_user (with pending agent application)
	mainActive := model.User{
		Username: "main_active", Password: "StrongPass123!", DisplayName: "Main Active", Email: "Main.Active@Example.com",
		Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", Quota: 2_000_000, UsedQuota: 100_000, AffCode: common.GetRandomString(6),
	}
	require.NoError(t, db.Create(&mainActive).Error)
	_, err := model.SubmitAgentApplicationTx(model.SubmitAgentApplicationParams{
		UserID: mainActive.Id, DesiredName: "Pending Main", DesiredPrefix: "pendingmain", ContactInfo: "tg:@pm", ApplyReason: "apply",
	})
	require.NoError(t, err)

	// 3. Disabled main_user
	mainDisabled := model.User{
		Username: "main_disabled", Password: "StrongPass123!", Email: "disabled@example.com",
		Role: common.RoleCommonUser, Status: common.UserStatusDisabled, Group: "default", Quota: 500_000, AffCode: common.GetRandomString(6),
	}
	require.NoError(t, db.Create(&mainDisabled).Error)

	// 4. Soft-deleted user
	deletedUser := model.User{
		Username: "ghost_deleted", Password: "StrongPass123!", Email: "ghost@example.com",
		Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", Quota: 100_000, AffCode: common.GetRandomString(6),
	}
	require.NoError(t, db.Create(&deletedUser).Error)
	require.NoError(t, db.Delete(&deletedUser).Error)

	// 5. Active L1 agent (with sub-agent creation enabled so we can create L2 & sub-user)
	allowSub := 1
	maxSub := 5
	l1Agent, l1User, err := model.CreateAgentTx(model.CreateAgentParams{
		Username:              "l1_active",
		Password:              "StrongPass123!",
		Email:                 "l1_active@example.com",
		Name:                  "L1 Active",
		SubdomainPrefix:       "l1active",
		DefaultWholesaleRatio: decimal.RequireFromString("0.8"),
		AllowCreateSubAgent:   &allowSub,
		MaxSubAgents:          &maxSub,
	})
	require.NoError(t, err)

	// 6. Suspended L1 agent
	l1Suspended, _, err := model.CreateAgentTx(model.CreateAgentParams{
		Username:              "l1_suspended",
		Password:              "StrongPass123!",
		Name:                  "L1 Suspended",
		SubdomainPrefix:       "l1susp",
		DefaultWholesaleRatio: decimal.RequireFromString("0.8"),
	})
	require.NoError(t, err)
	suspStatus := model.AgentStatusSuspended
	_, _, err = model.UpdateAgentTx(l1Suspended.ID, model.UpdateAgentParams{Status: &suspStatus})
	require.NoError(t, err)

	// 7. Disabled L1 agent
	l1Disabled, _, err := model.CreateAgentTx(model.CreateAgentParams{
		Username:              "l1_disabled",
		Password:              "StrongPass123!",
		Name:                  "L1 Disabled",
		SubdomainPrefix:       "l1disab",
		DefaultWholesaleRatio: decimal.RequireFromString("0.8"),
	})
	require.NoError(t, err)
	disStatus := model.AgentStatusDisabled
	_, _, err = model.UpdateAgentTx(l1Disabled.ID, model.UpdateAgentParams{Status: &disStatus})
	require.NoError(t, err)

	// 8. L2 sub-agent under L1
	_, l2User, _, err := model.CreateChildAgentTx(model.CreateChildAgentParams{
		ParentAgentID:         l1Agent.ID,
		Username:              "l2_subagent",
		Password:              "StrongPass123!",
		Name:                  "L2 SubAgent",
		SubdomainPrefix:       "l2sub",
		DefaultWholesaleRatio: decimal.RequireFromString("0.9"),
	})
	require.NoError(t, err)

	// 9. Sub-user under L1
	subUser, _, _, err := model.CreateAgentSubUserTx(model.CreateAgentSubUserParams{
		AgentID:  l1Agent.ID,
		Username: "sub_customer",
		Password: "StrongPass123!",
		Email:    "sub_customer@example.com",
	})
	require.NoError(t, err)

	// 10. ID vs Username ambiguity pair: user A has id=777, user B has username="777"
	ambUserByID := model.User{
		Id: 777, Username: "user_id_777", Password: "StrongPass123!",
		Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AffCode: common.GetRandomString(6),
	}
	require.NoError(t, db.Create(&ambUserByID).Error)
	ambUserByName := model.User{
		Username: "777", Password: "StrongPass123!",
		Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AffCode: common.GetRandomString(6),
	}
	require.NoError(t, db.Create(&ambUserByName).Error)

	type lookupResp struct {
		Success bool                          `json:"success"`
		Data    model.BotInternalLookupResult `json:"data"`
	}
	fetchLookup := func(t *testing.T, query string) lookupResp {
		t.Helper()
		rec := doBotRequest(t, engine, http.MethodGet, "/api/internal/bot/users/lookup?"+query, nil, authHdr, "")
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var resp lookupResp
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp))
		require.True(t, resp.Success)
		return resp
	}

	// Case-insensitive email lookup + pending agent application flag
	resp := fetchLookup(t, "keyword=main.active@example.com")
	assert.True(t, resp.Data.Found)
	assert.Equal(t, 1, resp.Data.ExactCount)
	assert.False(t, resp.Data.Ambiguous)
	require.NotNil(t, resp.Data.User)
	assert.Equal(t, mainActive.Id, resp.Data.User.UserID)
	assert.Equal(t, "email", resp.Data.User.MatchBy)
	assert.Equal(t, model.BotAccountTypeMainUser, resp.Data.User.AccountType)
	assert.True(t, resp.Data.User.AllowBind)
	assert.True(t, resp.Data.User.AllowEditBalance)
	assert.True(t, resp.Data.User.HasPendingAgentApplication)
	assert.Nil(t, resp.Data.User.AgentInfo)

	// No LIKE partial matching
	partialResp := fetchLookup(t, "keyword=main_act")
	assert.False(t, partialResp.Data.Found)
	assert.Equal(t, 0, partialResp.Data.ExactCount)
	assert.Nil(t, partialResp.Data.User)
	assert.Empty(t, partialResp.Data.Matches)

	// Soft-deleted excluded
	deletedResp := fetchLookup(t, "keyword=ghost_deleted")
	assert.False(t, deletedResp.Data.Found)
	assert.Equal(t, 0, deletedResp.Data.ExactCount)

	// Ambiguity guard + match_by=id disambiguation
	ambResp := fetchLookup(t, "keyword=777")
	assert.True(t, ambResp.Data.Found)
	assert.Equal(t, 2, ambResp.Data.ExactCount)
	assert.True(t, ambResp.Data.Ambiguous)
	assert.Nil(t, ambResp.Data.User, "ambiguous match must keep user=null")
	require.Len(t, ambResp.Data.Matches, 2)
	assert.Equal(t, "id", ambResp.Data.Matches[0].MatchBy)
	assert.Equal(t, "username", ambResp.Data.Matches[1].MatchBy)

	disambResp := fetchLookup(t, "keyword=777&match_by=id")
	assert.True(t, disambResp.Data.Found)
	assert.False(t, disambResp.Data.Ambiguous)
	require.NotNil(t, disambResp.Data.User)
	assert.Equal(t, 777, disambResp.Data.User.UserID)
	assert.Equal(t, "id", disambResp.Data.User.MatchBy)

	// All 5 account types + non-active states
	cases := []struct {
		name            string
		query           string
		wantType        string
		wantAllow       bool
		wantRejectCode  string
		wantHasAgentObj bool
	}{
		{"admin", "keyword=admin_lookup", model.BotAccountTypeAdmin, false, model.BotCodeAdminForbidden, false},
		{"main_disabled", "keyword=main_disabled", model.BotAccountTypeMainUser, false, model.BotCodeUserDisabled, false},
		{"l1_active", fmt.Sprintf("keyword=%d&match_by=id", l1User.Id), model.BotAccountTypeLevel1Agent, true, "", true},
		{"l1_suspended", "keyword=l1_suspended", model.BotAccountTypeLevel1Agent, false, model.BotCodeAgentSuspended, true},
		{"l1_disabled", "keyword=l1_disabled", model.BotAccountTypeLevel1Agent, false, model.BotCodeAgentDisabled, true},
		{"l2_sub_agent", fmt.Sprintf("keyword=%d&match_by=id", l2User.Id), model.BotAccountTypeSubAgent, false, model.BotCodeSubAgentForbidden, true},
		{"sub_user", fmt.Sprintf("keyword=%d&match_by=id", subUser.Id), model.BotAccountTypeSubUser, false, model.BotCodeSubUserForbidden, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := fetchLookup(t, tc.query)
			require.NotNil(t, r.Data.User)
			assert.Equal(t, tc.wantType, r.Data.User.AccountType)
			assert.Equal(t, tc.wantAllow, r.Data.User.AllowBind)
			assert.Equal(t, tc.wantAllow, r.Data.User.AllowEditBalance)
			assert.Equal(t, tc.wantRejectCode, r.Data.User.RejectCode)
			if !tc.wantAllow {
				assert.NotEmpty(t, r.Data.User.RejectReason)
			}
			if tc.wantHasAgentObj {
				assert.NotNil(t, r.Data.User.AgentInfo)
			} else {
				assert.Nil(t, r.Data.User.AgentInfo)
			}
		})
	}
}

func TestBotInternalWalletAdjustGrantAndConservation(t *testing.T) {
	engine, db := setupBotInternalControllerTest(t)
	authHdr := map[string]string{"X-Bot-Secret": testBotSecret}

	mainUser := model.User{
		Username: "wallet_main", Password: "StrongPass123!", Email: "wallet_main@example.com",
		Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", Quota: 1_000_000, AffCode: common.GetRandomString(6),
	}
	require.NoError(t, db.Create(&mainUser).Error)

	adminUser := model.User{
		Username: "wallet_admin", Password: "StrongPass123!",
		Role: common.RoleAdminUser, Status: common.UserStatusEnabled, Group: "default", Quota: 500_000, AffCode: common.GetRandomString(6),
	}
	require.NoError(t, db.Create(&adminUser).Error)

	disabledMain := model.User{
		Username: "wallet_disabled", Password: "StrongPass123!",
		Role: common.RoleCommonUser, Status: common.UserStatusDisabled, Group: "default", Quota: 500_000, AffCode: common.GetRandomString(6),
	}
	require.NoError(t, db.Create(&disabledMain).Error)

	allowSub := 1
	maxSub := 5
	l1Agent, l1User, err := model.CreateAgentTx(model.CreateAgentParams{
		Username:              "wallet_l1",
		Password:              "StrongPass123!",
		Name:                  "Wallet L1",
		SubdomainPrefix:       "walletl1",
		DefaultWholesaleRatio: decimal.RequireFromString("0.8"),
		AllowCreateSubAgent:   &allowSub,
		MaxSubAgents:          &maxSub,
	})
	require.NoError(t, err)

	suspL1, suspL1User, err := model.CreateAgentTx(model.CreateAgentParams{
		Username:              "wallet_l1_susp",
		Password:              "StrongPass123!",
		Name:                  "Wallet L1 Susp",
		SubdomainPrefix:       "walletl1susp",
		DefaultWholesaleRatio: decimal.RequireFromString("0.8"),
	})
	require.NoError(t, err)
	suspStatus := model.AgentStatusSuspended
	_, _, err = model.UpdateAgentTx(suspL1.ID, model.UpdateAgentParams{Status: &suspStatus})
	require.NoError(t, err)

	_, l2User, _, err := model.CreateChildAgentTx(model.CreateChildAgentParams{
		ParentAgentID:         l1Agent.ID,
		Username:              "wallet_l2",
		Password:              "StrongPass123!",
		Name:                  "Wallet L2",
		SubdomainPrefix:       "walletl2",
		DefaultWholesaleRatio: decimal.RequireFromString("0.9"),
	})
	require.NoError(t, err)

	subUser, _, _, err := model.CreateAgentSubUserTx(model.CreateAgentSubUserParams{
		AgentID:  l1Agent.ID,
		Username: "wallet_sub",
		Password: "StrongPass123!",
	})
	require.NoError(t, err)

	assertL1Balanced := func(t *testing.T) {
		t.Helper()
		localRep, rErr := service.ReconcileAgent(l1Agent.ID)
		require.NoError(t, rErr)
		assert.Zero(t, localRep.Diff, "L1 local reconcile Diff must be 0")
		assert.True(t, localRep.Balanced)

		treeRep, tErr := service.ReconcileAgentTree(l1Agent.ID)
		require.NoError(t, tErr)
		assert.Zero(t, treeRep.Diff, "L1 tree reconcile Diff must be 0")
		assert.True(t, treeRep.Balanced)
	}

	type adjustResp struct {
		Success bool                          `json:"success"`
		Code    string                        `json:"code"`
		Message string                        `json:"message"`
		Data    model.BotInternalAdjustResult `json:"data"`
	}
	postAdjust := func(t *testing.T, path string, payload map[string]any) (*httptest.ResponseRecorder, adjustResp) {
		t.Helper()
		rec := doBotRequest(t, engine, http.MethodPost, path, payload, authHdr, "")
		var resp adjustResp
		_ = common.Unmarshal(rec.Body.Bytes(), &resp)
		return rec, resp
	}

	// 1. main_user via /grant-quota alias -> 1_000_000 -> 1_500_000 + verify logs & audit_logs
	rec, resp := postAdjust(t, "/api/internal/bot/grant-quota", map[string]any{
		"user_id":         mainUser.Id,
		"quota":           500_000,
		"idempotency_key": "tgbot:order:10001",
		"remark":          "Telegram topup\norder",
		"source":          "telegram",
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.True(t, resp.Success)
	assert.False(t, resp.Data.IdempotentReplay)
	assert.Equal(t, model.BotAccountTypeMainUser, resp.Data.AccountType)
	assert.Equal(t, model.BotWalletActionGrant, resp.Data.Action)
	assert.Equal(t, int64(1_000_000), resp.Data.BeforeQuota)
	assert.Equal(t, int64(1_500_000), resp.Data.AfterQuota)
	assert.Equal(t, int64(500_000), resp.Data.DeltaQuota)

	var topupLogs []model.Log
	require.NoError(t, db.Where("user_id = ? AND type = ?", mainUser.Id, model.LogTypeTopup).Find(&topupLogs).Error)
	require.Len(t, topupLogs, 1)
	assert.Contains(t, topupLogs[0].Other, `"admin_username":"bot:telegram"`)
	assert.Contains(t, topupLogs[0].Other, `"auth_method":"bot_secret"`)

	var auditLogs []model.AuditLog
	require.NoError(t, db.Where("action = ?", "user.quota_add").Find(&auditLogs).Error)
	require.Len(t, auditLogs, 1)
	assert.Equal(t, 0, auditLogs[0].UserId, "bot actor must not misattribute target customer user_id")
	assert.Equal(t, "bot:telegram", auditLogs[0].Username)
	assert.Equal(t, "bot_secret", auditLogs[0].AuthMethod)
	assert.Equal(t, common.RoleRootUser, auditLogs[0].ActorRole)
	require.NotNil(t, auditLogs[0].Other.AdminInfo)
	assert.Equal(t, "bot:telegram", auditLogs[0].Other.AdminInfo.AdminUsername)
	assert.Equal(t, "bot_secret", auditLogs[0].Other.AdminInfo.AuthMethod)
	require.NotNil(t, auditLogs[0].Other.Op)
	assert.Equal(t, fmt.Sprintf("%d", mainUser.Id), fmt.Sprintf("%s", auditLogs[0].Other.Op.Params["target_user_id"]))
	assert.Equal(t, fmt.Sprintf("%q", mainUser.Username), fmt.Sprintf("%s", auditLogs[0].Other.Op.Params["target_username"]))

	// Replay same /grant-quota -> 200 idempotent_replay: true, NO duplicate log rows!
	recReplay, respReplay := postAdjust(t, "/api/internal/bot/grant-quota", map[string]any{
		"user_id":         mainUser.Id,
		"quota":           500_000,
		"idempotency_key": "tgbot:order:10001",
		"source":          "telegram",
	})
	require.Equal(t, http.StatusOK, recReplay.Code)
	assert.True(t, respReplay.Data.IdempotentReplay)
	assert.Equal(t, resp.Data.OperationID, respReplay.Data.OperationID)
	var logCount int64
	require.NoError(t, db.Model(&model.Log{}).Where("user_id = ? AND type = ?", mainUser.Id, model.LogTypeTopup).Count(&logCount).Error)
	assert.Equal(t, int64(1), logCount, "replayed request must not write duplicate logs")

	// Conflict on same idempotency_key with different amount -> 409 IDEMPOTENCY_CONFLICT
	recConflict, respConflict := postAdjust(t, "/api/internal/bot/grant-quota", map[string]any{
		"user_id":         mainUser.Id,
		"quota":           600_000,
		"idempotency_key": "tgbot:order:10001",
	})
	assert.Equal(t, http.StatusConflict, recConflict.Code)
	assert.Equal(t, model.BotCodeIdempotencyConflict, respConflict.Code)

	// 2. main_user deduct + insufficient balance + set with expected_quota CAS (stale 409 + exact 200 + zero-delta 200)
	recDed, respDed := postAdjust(t, "/api/internal/bot/wallet/adjust", map[string]any{
		"user_id":         mainUser.Id,
		"action":          "deduct",
		"quota":           300_000,
		"idempotency_key": "ops:deduct:10002",
	})
	require.Equal(t, http.StatusOK, recDed.Code)
	assert.Equal(t, int64(1_200_000), respDed.Data.AfterQuota)
	assert.Equal(t, int64(-300_000), respDed.Data.DeltaQuota)

	recInsuff, respInsuff := postAdjust(t, "/api/internal/bot/wallet/adjust", map[string]any{
		"user_id":         mainUser.Id,
		"action":          "deduct",
		"quota":           9_000_000,
		"idempotency_key": "ops:deduct:insuff",
	})
	assert.Equal(t, http.StatusBadRequest, recInsuff.Code)
	assert.Equal(t, model.BotCodeInsufficientBalance, respInsuff.Code)

	// Stale expected_quota -> 409 QUOTA_MISMATCH + data.current_quota
	recMismatch := doBotRequest(t, engine, http.MethodPost, "/api/internal/bot/wallet/adjust", map[string]any{
		"user_id":         mainUser.Id,
		"action":          "set",
		"quota":           2_000_000,
		"expected_quota":  999_999,
		"idempotency_key": "ops:set:mismatch",
	}, authHdr, "")
	assert.Equal(t, http.StatusConflict, recMismatch.Code)
	mismatchBody := decodeJSONMap(t, recMismatch)
	assert.Equal(t, model.BotCodeQuotaMismatch, mismatchBody["code"])
	mismatchData, ok := mismatchBody["data"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, float64(1_200_000), mismatchData["current_quota"])

	// Matching expected_quota -> 200
	recSetOK, respSetOK := postAdjust(t, "/api/internal/bot/wallet/adjust", map[string]any{
		"user_id":         mainUser.Id,
		"action":          "set",
		"quota":           2_000_000,
		"expected_quota":  1_200_000,
		"idempotency_key": "ops:set:cas_ok",
	})
	require.Equal(t, http.StatusOK, recSetOK.Code)
	assert.Equal(t, int64(2_000_000), respSetOK.Data.AfterQuota)
	assert.Equal(t, int64(800_000), respSetOK.Data.DeltaQuota)

	// Same key but omitting expected_quota -> 409 IDEMPOTENCY_CONFLICT
	recSetConflict, respSetConflict := postAdjust(t, "/api/internal/bot/wallet/adjust", map[string]any{
		"user_id":         mainUser.Id,
		"action":          "set",
		"quota":           2_000_000,
		"idempotency_key": "ops:set:cas_ok",
	})
	assert.Equal(t, http.StatusConflict, recSetConflict.Code)
	assert.Equal(t, model.BotCodeIdempotencyConflict, respSetConflict.Code)

	// Zero-delta set -> 200
	recZero, respZero := postAdjust(t, "/api/internal/bot/wallet/adjust", map[string]any{
		"user_id":         mainUser.Id,
		"action":          "set",
		"quota":           2_000_000,
		"idempotency_key": "ops:set:zero_delta",
	})
	require.Equal(t, http.StatusOK, recZero.Code)
	assert.Equal(t, int64(0), respZero.Data.DeltaQuota)

	// Overflow MaxWalletQuota -> 400 INVALID_PARAMETERS
	recOverflow, respOverflow := postAdjust(t, "/api/internal/bot/wallet/adjust", map[string]any{
		"user_id":         mainUser.Id,
		"action":          "grant",
		"quota":           common.MaxWalletQuota,
		"idempotency_key": "ops:grant:overflow",
	})
	assert.Equal(t, http.StatusBadRequest, recOverflow.Code)
	assert.Equal(t, model.BotCodeInvalidParameters, respOverflow.Code)

	// 3. level1_agent: grant, deduct, set (+delta, -delta, 0-delta), /grant-quota -> ReconcileAgent & ReconcileAgentTree Diff == 0 + agent_audit_logs
	recL1Grant, respL1Grant := postAdjust(t, "/api/internal/bot/grant-quota", map[string]any{
		"user_id":         l1User.Id,
		"quota":           5_000_000,
		"idempotency_key": "l1:grant:0001",
		"source":          "ops-panel",
		"remark":          "L1 initial fund",
	})
	require.Equal(t, http.StatusOK, recL1Grant.Code, recL1Grant.Body.String())
	assert.Equal(t, model.BotAccountTypeLevel1Agent, respL1Grant.Data.AccountType)
	assert.Equal(t, l1Agent.ID, respL1Grant.Data.AgentID)
	assert.Positive(t, respL1Grant.Data.AgentLedgerID)
	assert.Equal(t, model.AgentLedgerTypePlatformFund, respL1Grant.Data.AgentLedgerType)
	assertL1Balanced(t)

	// Verify agent_audit_logs fields (ActorUserID=0, ActorUsername="bot:ops-panel", ActorRole="system", Action="agent.fund")
	auditRows, _, err := model.ListAgentAuditLogs(model.AgentAuditFilter{AgentID: l1Agent.ID, Action: "agent.fund"}, 0, 10)
	require.NoError(t, err)
	require.Len(t, auditRows, 1)
	assert.Equal(t, 0, auditRows[0].ActorUserID)
	assert.Equal(t, "bot:ops-panel", auditRows[0].ActorUsername)
	assert.Equal(t, "system", auditRows[0].ActorRole)
	assert.Equal(t, "agent.fund", auditRows[0].Action)

	// L1 deduct -> platform_deduct
	recL1Ded, respL1Ded := postAdjust(t, "/api/internal/bot/wallet/adjust", map[string]any{
		"user_id":         l1User.Id,
		"action":          "deduct",
		"quota":           1_000_000,
		"idempotency_key": "l1:deduct:0002",
		"source":          "ops-panel",
	})
	require.Equal(t, http.StatusOK, recL1Ded.Code)
	assert.Equal(t, model.AgentLedgerTypePlatformDeduct, respL1Ded.Data.AgentLedgerType)
	assert.Equal(t, int64(4_000_000), respL1Ded.Data.AfterQuota)
	assertL1Balanced(t)

	// L1 set upward (+2_000_000 -> platform_fund)
	recL1SetUp, respL1SetUp := postAdjust(t, "/api/internal/bot/wallet/adjust", map[string]any{
		"user_id":         l1User.Id,
		"action":          "set",
		"quota":           6_000_000,
		"expected_quota":  4_000_000,
		"idempotency_key": "l1:set_up:0003",
	})
	require.Equal(t, http.StatusOK, recL1SetUp.Code)
	assert.Equal(t, model.AgentLedgerTypePlatformFund, respL1SetUp.Data.AgentLedgerType)
	assertL1Balanced(t)

	// L1 set downward (-1_500_000 -> platform_deduct)
	recL1SetDown, respL1SetDown := postAdjust(t, "/api/internal/bot/wallet/adjust", map[string]any{
		"user_id":         l1User.Id,
		"action":          "set",
		"quota":           4_500_000,
		"idempotency_key": "l1:set_down:0004",
	})
	require.Equal(t, http.StatusOK, recL1SetDown.Code)
	assert.Equal(t, model.AgentLedgerTypePlatformDeduct, respL1SetDown.Data.AgentLedgerType)
	assertL1Balanced(t)

	// L1 set zero-delta -> no ledger created, still balanced
	recL1SetZero, respL1SetZero := postAdjust(t, "/api/internal/bot/wallet/adjust", map[string]any{
		"user_id":         l1User.Id,
		"action":          "set",
		"quota":           4_500_000,
		"idempotency_key": "l1:set_zero:0005",
	})
	require.Equal(t, http.StatusOK, recL1SetZero.Code)
	assert.Zero(t, respL1SetZero.Data.AgentLedgerID)
	assert.Empty(t, respL1SetZero.Data.AgentLedgerType)
	assertL1Balanced(t)

	// 4. Forbidden & 404 targets
	forbiddenCases := []struct {
		name       string
		userID     int
		wantStatus int
		wantCode   string
	}{
		{"admin", adminUser.Id, http.StatusForbidden, model.BotCodeAdminForbidden},
		{"sub_agent_l2", l2User.Id, http.StatusForbidden, model.BotCodeSubAgentForbidden},
		{"sub_user", subUser.Id, http.StatusForbidden, model.BotCodeSubUserForbidden},
		{"disabled_main", disabledMain.Id, http.StatusForbidden, model.BotCodeUserDisabled},
		{"suspended_l1", suspL1User.Id, http.StatusForbidden, model.BotCodeAgentSuspended},
		{"not_found", 9999999, http.StatusNotFound, model.BotCodeUserNotFound},
	}
	for _, tc := range forbiddenCases {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			recReject, respReject := postAdjust(t, "/api/internal/bot/wallet/adjust", map[string]any{
				"user_id":         tc.userID,
				"action":          "grant",
				"quota":           10_000,
				"idempotency_key": "reject_case_" + tc.name,
			})
			assert.Equal(t, tc.wantStatus, recReject.Code)
			assert.Equal(t, tc.wantCode, respReject.Code)
			assert.NotEmpty(t, respReject.Message)
		})
	}

	// 5. 20-way HTTP concurrency race on L1: same-key + mixed-key
	t.Run("http_20way_concurrency_same_and_mixed_keys", func(t *testing.T) {
		const workers = 20
		var wg sync.WaitGroup
		var createdCount atomic.Int32
		var replayCount atomic.Int32
		var failCount atomic.Int32
		start := make(chan struct{})
		for range workers {
			wg.Go(func() {
				<-start
				r, body := postAdjust(t, "/api/internal/bot/grant-quota", map[string]any{
					"user_id":         l1User.Id,
					"quota":           100_000,
					"idempotency_key": "http_race_same_l1_01",
					"source":          "telegram",
				})
				if r.Code != http.StatusOK || !body.Success {
					failCount.Add(1)
					return
				}
				if body.Data.IdempotentReplay {
					replayCount.Add(1)
				} else {
					createdCount.Add(1)
				}
			})
		}
		close(start)
		wg.Wait()
		assert.Zero(t, failCount.Load())
		assert.Equal(t, int32(1), createdCount.Load())
		assert.Equal(t, int32(workers-1), replayCount.Load())
		assertL1Balanced(t)

		// Mixed 20-way distinct keys (10 grant 50k, 10 deduct 20k => net +300k)
		var mixFail atomic.Int32
		mixStart := make(chan struct{})
		for i := range workers {
			idx := i
			wg.Go(func() {
				<-mixStart
				act := "grant"
				amt := 50_000
				if idx%2 == 1 {
					act = "deduct"
					amt = 20_000
				}
				r, body := postAdjust(t, "/api/internal/bot/wallet/adjust", map[string]any{
					"user_id":         l1User.Id,
					"action":          act,
					"quota":           amt,
					"idempotency_key": fmt.Sprintf("http_race_mix_%02d", idx),
					"source":          "ops",
				})
				if r.Code != http.StatusOK || !body.Success {
					mixFail.Add(1)
				}
			})
		}
		close(mixStart)
		wg.Wait()
		assert.Zero(t, mixFail.Load())

		var finalL1 model.User
		require.NoError(t, db.First(&finalL1, l1User.Id).Error)
		// 4_500_000 + 100_000 (same key) + 300_000 (mixed net) = 4_900_000
		assert.Equal(t, 4_900_000, finalL1.Quota)
		assertL1Balanced(t)
	})
}

func TestBotInternalPostgresFullReconcileAndConcurrency(t *testing.T) {
	pgDSN := strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN"))
	if pgDSN == "" {
		t.Skip("TEST_POSTGRES_DSN not configured")
	}
	gin.SetMode(gin.TestMode)

	db, err := gorm.Open(postgres.New(postgres.Config{
		DSN:                  pgDSN,
		PreferSimpleProtocol: true,
	}), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	oldDB := model.DB
	oldLogDB := model.LOG_DB
	oldRedis := common.RedisEnabled
	oldMainType := common.MainDatabaseType()
	oldLogType := common.LogDatabaseType()
	oldAgentCfg := agent_setting.GetConfig()

	model.DB = db
	model.LOG_DB = db
	common.RedisEnabled = false
	common.SetMainDatabaseType(common.DatabaseTypePostgreSQL)
	common.SetLogDatabaseType(common.DatabaseTypePostgreSQL)
	model.InitAgentDialectCols()
	agent_setting.SetConfig(agent_setting.Config{
		Enabled:       true,
		RootDomain:    "28.al",
		PrimaryDomain: "new.28.al",
	})
	t.Setenv("BOT_INTERNAL_SECRET", testBotSecret)
	t.Setenv("BOT_INTERNAL_ALLOWED_IPS", "")
	t.Setenv("BOT_INTERNAL_RATE_LIMIT_PER_MIN", "300")
	t.Setenv("BOT_INTERNAL_AUTH_FAIL_LIMIT", "10")
	agent_setting.ReloadBotInternalConfigForTest()
	middleware.ResetBotInternalRateLimitersForTest()
	t.Cleanup(func() {
		model.DB = oldDB
		model.LOG_DB = oldLogDB
		common.RedisEnabled = oldRedis
		common.SetMainDatabaseType(oldMainType)
		common.SetLogDatabaseType(oldLogType)
		model.InitAgentDialectCols()
		agent_setting.SetConfig(oldAgentCfg)
		agent_setting.ReloadBotInternalConfigForTest()
		middleware.ResetBotInternalRateLimitersForTest()
	})

	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.UserSession{},
		&model.SystemTask{},
		&model.Log{},
		&model.AuditLog{},
		&model.Agent{},
		&model.AgentSubUser{},
		&model.AgentPricingTemplate{},
		&model.AgentPriceRule{},
		&model.AgentLedger{},
		&model.AgentProfitRecord{},
		&model.AgentAuditLog{},
		&model.AgentApplication{},
		&model.BotInternalQuotaOp{},
	))

	engine := gin.New()
	engine.Use(middleware.AgentDomainResolver())
	botGroup := engine.Group("/api/internal/bot")
	botGroup.Use(middleware.RouteTag("bot_internal"), middleware.DisableCache(), middleware.BodyStorageCleanup(), middleware.BotInternalAuth())
	{
		botGroup.GET("/users/lookup", BotInternalLookupUsers)
		botGroup.POST("/wallet/adjust", BotInternalAdjustWallet)
		botGroup.POST("/grant-quota", BotInternalGrantQuota)
	}

	suffix := common.GetRandomString(6)
	allowSub := 1
	maxSub := 5
	l1Agent, l1User, err := model.CreateAgentTx(model.CreateAgentParams{
		Username:              "pg_bot_l1_" + suffix,
		Password:              "StrongPass123!",
		Name:                  "PG Bot L1 " + suffix,
		SubdomainPrefix:       "pgbotl1" + strings.ToLower(suffix),
		DefaultWholesaleRatio: decimal.RequireFromString("0.8"),
		AllowCreateSubAgent:   &allowSub,
		MaxSubAgents:          &maxSub,
	})
	require.NoError(t, err)

	_, _, _, err = model.CreateChildAgentTx(model.CreateChildAgentParams{
		ParentAgentID:         l1Agent.ID,
		Username:              "pg_bot_l2_" + suffix,
		Password:              "StrongPass123!",
		Name:                  "PG Bot L2 " + suffix,
		SubdomainPrefix:       "pgbotl2" + strings.ToLower(suffix),
		DefaultWholesaleRatio: decimal.RequireFromString("0.9"),
	})
	require.NoError(t, err)

	authHdr := map[string]string{"X-Bot-Secret": testBotSecret}
	const workers = 20
	var wg sync.WaitGroup
	var sameOK, sameReplay, sameFail atomic.Int32
	start := make(chan struct{})
	for range workers {
		wg.Go(func() {
			<-start
			rec := doBotRequest(t, engine, http.MethodPost, "/api/internal/bot/grant-quota", map[string]any{
				"user_id":         l1User.Id,
				"quota":           1_000_000,
				"idempotency_key": "pg_http_same_" + suffix,
				"source":          "telegram",
			}, authHdr, "")
			if rec.Code != http.StatusOK {
				sameFail.Add(1)
				return
			}
			var body struct {
				Success bool                          `json:"success"`
				Data    model.BotInternalAdjustResult `json:"data"`
			}
			if err := common.Unmarshal(rec.Body.Bytes(), &body); err != nil || !body.Success {
				sameFail.Add(1)
				return
			}
			if body.Data.IdempotentReplay {
				sameReplay.Add(1)
			} else {
				sameOK.Add(1)
			}
		})
	}
	close(start)
	wg.Wait()
	assert.Zero(t, sameFail.Load())
	assert.Equal(t, int32(1), sameOK.Load())
	assert.Equal(t, int32(workers-1), sameReplay.Load())

	var mixFail atomic.Int32
	mixStart := make(chan struct{})
	for i := range workers {
		idx := i
		wg.Go(func() {
			<-mixStart
			act := "grant"
			amt := 50_000
			if idx%2 == 1 {
				act = "deduct"
				amt = 20_000
			}
			rec := doBotRequest(t, engine, http.MethodPost, "/api/internal/bot/wallet/adjust", map[string]any{
				"user_id":         l1User.Id,
				"action":          act,
				"quota":           amt,
				"idempotency_key": fmt.Sprintf("pg_http_mix_%s_%02d", suffix, idx),
				"source":          "ops-panel",
			}, authHdr, "")
			if rec.Code != http.StatusOK {
				mixFail.Add(1)
			}
		})
	}
	close(mixStart)
	wg.Wait()
	assert.Zero(t, mixFail.Load())

	var finalL1 model.User
	require.NoError(t, db.First(&finalL1, l1User.Id).Error)
	assert.Equal(t, 1_300_000, finalL1.Quota)

	localRep, err := service.ReconcileAgent(l1Agent.ID)
	require.NoError(t, err)
	assert.Zero(t, localRep.Diff, "PG L1 local reconcile Diff must be 0")
	assert.True(t, localRep.Balanced)

	treeRep, err := service.ReconcileAgentTree(l1Agent.ID)
	require.NoError(t, err)
	assert.Zero(t, treeRep.Diff, "PG L1 tree reconcile Diff must be 0")
	assert.True(t, treeRep.Balanced)
}

func TestBotInternalStrictJSONValidation(t *testing.T) {
	engine, db := setupBotInternalControllerTest(t)
	authHdr := map[string]string{"X-Bot-Secret": testBotSecret}

	user := model.User{
		Username: "strict_json_u", Password: "StrongPass123!",
		Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", Quota: 1_000_000, AffCode: common.GetRandomString(6),
	}
	require.NoError(t, db.Create(&user).Error)

	cases := []struct {
		name string
		path string
		raw  string
	}{
		{
			name: "unknown_field_expectedQuota_typo_on_adjust",
			path: "/api/internal/bot/wallet/adjust",
			raw:  fmt.Sprintf(`{"user_id":%d,"action":"set","quota":500000,"expectedQuota":999,"idempotency_key":"strict_json_01"}`, user.Id),
		},
		{
			name: "unknown_field_action_on_grant_quota",
			path: "/api/internal/bot/grant-quota",
			raw:  fmt.Sprintf(`{"user_id":%d,"action":"deduct","quota":500000,"idempotency_key":"strict_json_02"}`, user.Id),
		},
		{
			name: "unknown_field_expected_quota_on_grant_quota",
			path: "/api/internal/bot/grant-quota",
			raw:  fmt.Sprintf(`{"user_id":%d,"quota":500000,"expected_quota":1000000,"idempotency_key":"strict_json_03"}`, user.Id),
		},
		{
			name: "trailing_json_object",
			path: "/api/internal/bot/wallet/adjust",
			raw:  fmt.Sprintf(`{"user_id":%d,"action":"grant","quota":100,"idempotency_key":"strict_json_04"}{"extra":1}`, user.Id),
		},
		{
			name: "non_object_null",
			path: "/api/internal/bot/wallet/adjust",
			raw:  `null`,
		},
		{
			name: "non_object_array",
			path: "/api/internal/bot/wallet/adjust",
			raw:  `[1,2,3]`,
		},
		{
			name: "non_object_number",
			path: "/api/internal/bot/grant-quota",
			raw:  `123`,
		},
		{
			name: "float_quota_1_5",
			path: "/api/internal/bot/wallet/adjust",
			raw:  fmt.Sprintf(`{"user_id":%d,"action":"grant","quota":1.5,"idempotency_key":"strict_json_05"}`, user.Id),
		},
		{
			name: "float_quota_1_0",
			path: "/api/internal/bot/wallet/adjust",
			raw:  fmt.Sprintf(`{"user_id":%d,"action":"grant","quota":1.0,"idempotency_key":"strict_json_06"}`, user.Id),
		},
		{
			name: "scientific_notation_quota",
			path: "/api/internal/bot/wallet/adjust",
			raw:  fmt.Sprintf(`{"user_id":%d,"action":"grant","quota":1e5,"idempotency_key":"strict_json_07"}`, user.Id),
		},
		{
			name: "int64_overflow_quota",
			path: "/api/internal/bot/wallet/adjust",
			raw:  fmt.Sprintf(`{"user_id":%d,"action":"grant","quota":99999999999999999999999,"idempotency_key":"strict_json_08"}`, user.Id),
		},
		{
			name: "float_expected_quota",
			path: "/api/internal/bot/wallet/adjust",
			raw:  fmt.Sprintf(`{"user_id":%d,"action":"set","quota":500,"expected_quota":1000000.0,"idempotency_key":"strict_json_09"}`, user.Id),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doBotRequest(t, engine, http.MethodPost, tc.path, tc.raw, authHdr, "")
			assert.Equal(t, http.StatusBadRequest, rec.Code, "body: %s", rec.Body.String())
			assert.Equal(t, model.BotCodeInvalidParameters, decodeJSONMap(t, rec)["code"])
		})
	}

	// Ensure none of the rejected requests modified user balance.
	var reloaded model.User
	require.NoError(t, db.First(&reloaded, user.Id).Error)
	assert.Equal(t, 1_000_000, reloaded.Quota)
}
