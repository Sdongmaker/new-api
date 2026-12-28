package controller

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type agent3LevelAPIFixture struct {
	db       *gorm.DB
	rootUser *model.User
	l1       *model.Agent
	l1User   *model.User
}

func setupAgent3LevelAPIFixture(t *testing.T) *agent3LevelAPIFixture {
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
	oldCfg := agent_setting.GetConfig()
	oldPassLogin := common.PasswordLoginEnabled
	oldReg := common.RegisterEnabled
	oldPassReg := common.PasswordRegisterEnabled
	oldEmailVer := common.EmailVerificationEnabled
	oldGenToken := constant.GenerateDefaultToken

	model.DB = db
	model.LOG_DB = db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	model.InitAgentDialectCols()
	common.RedisEnabled = false
	common.PasswordLoginEnabled = true
	common.RegisterEnabled = true
	common.PasswordRegisterEnabled = true
	common.EmailVerificationEnabled = false
	constant.GenerateDefaultToken = false
	agent_setting.SetConfig(agent_setting.Config{
		Enabled:       true,
		RootDomain:    "28.al",
		PrimaryDomain: "new.28.al",
	})
	_ = service.InvalidateAgentDomainCache(t.Context())
	_ = service.InvalidateAgentPricingCache(t.Context())

	t.Cleanup(func() {
		model.DB = oldDB
		model.LOG_DB = oldLogDB
		common.RedisEnabled = oldRedis
		common.PasswordLoginEnabled = oldPassLogin
		common.RegisterEnabled = oldReg
		common.PasswordRegisterEnabled = oldPassReg
		common.EmailVerificationEnabled = oldEmailVer
		constant.GenerateDefaultToken = oldGenToken
		agent_setting.SetConfig(oldCfg)
		_ = service.InvalidateAgentDomainCache(t.Context())
		_ = service.InvalidateAgentPricingCache(t.Context())
	})

	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.UserSession{},
		&model.AuthFlow{},
		&model.UserAccessToken{},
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
		&model.AgentApplication{},
		&model.Channel{},
		&model.Ability{},
		&model.Model{},
		&model.Vendor{},
	))
	require.NoError(t, db.Create(&model.Channel{
		Id:     1,
		Type:   1,
		Name:   "test-ch",
		Models: "gpt-4o",
		Group:  "default",
		Status: common.ChannelStatusEnabled,
	}).Error)
	require.NoError(t, db.Create(&model.Ability{
		Group:     "default",
		Model:     "gpt-4o",
		ChannelId: 1,
		Enabled:   true,
	}).Error)

	pwHash, err := common.HashAccountPassword("StrongPass123!")
	require.NoError(t, err)

	rootUser := &model.User{
		Username:    "root_3lvl",
		Password:    pwHash,
		Email:       "root3@28.al",
		DisplayName: "Root",
		Role:        common.RoleRootUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AffCode:     "RT3L",
		AuthVersion: 1,
	}
	require.NoError(t, db.Create(rootUser).Error)

	l1, l1User, err := model.CreateAgentTx(model.CreateAgentParams{
		Username:              "alice_l1",
		Password:              "StrongPass123!",
		Email:                 "alice@28.al",
		Name:                  "Alice L1",
		BrandName:             "Alice Cloud",
		SubdomainPrefix:       "alice",
		DefaultWholesaleRatio: decimal.RequireFromString("0.8"),
		AllowedModels:         []string{"gpt-4o", "gpt-4o-mini", "claude-3-5-sonnet"},
		AllowedGroups:         []string{"default", "vip"},
		AllowSelfRegister:     1,
	})
	require.NoError(t, err)
	_, _, err = model.PlatformFundAgentTx(l1.ID, "fund", 10_000_000, "3lvl-api-fund-l1-0001", rootUser.Id, "root", "seed L1")
	require.NoError(t, err)
	_ = service.InvalidateAgentDomainCache(t.Context())

	return &agent3LevelAPIFixture{
		db:       db,
		rootUser: rootUser,
		l1:       l1,
		l1User:   l1User,
	}
}

func doJSONReq(engine *gin.Engine, method, path, host string, body any, headers map[string]string) *httptest.ResponseRecorder {
	var reader *bytes.Reader
	if body != nil {
		raw, _ := common.Marshal(body)
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Host = host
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

func build3LevelTestEngine(actorFn func(*gin.Context)) *gin.Engine {
	engine := gin.New()
	engine.Use(middleware.AgentDomainResolver())

	api := engine.Group("/api")
	api.POST("/user/login", Login)

	admin := api.Group("/admin/agents")
	admin.Use(actorFn)
	{
		admin.GET("", AdminListAgents)
		admin.POST("", AdminCreateAgent)
		admin.GET("/:id", AdminGetAgent)
		admin.PUT("/:id", AdminUpdateAgent)
		admin.POST("/:id/fund", AdminFundAgent)
		admin.GET("/:id/wholesale-rules", AdminGetAgentWholesaleRules)
		admin.PUT("/:id/wholesale-rules", AdminUpdateAgentWholesaleRules)
		admin.GET("/:id/reconcile", AdminGetAgentReconcile)
		admin.GET("/:id/reconcile-tree", AdminGetAgentReconcileTree)
		admin.POST("/:id/profit/settle-now", AdminSettleAgentProfitNow)
	}

	agentRead := api.Group("/agent")
	agentRead.Use(actorFn, middleware.AgentAuth(true))
	{
		agentRead.GET("/overview", AgentGetOverview)
		agentRead.GET("/reconcile", AgentGetReconcile)
		agentRead.GET("/ledger", AgentListLedger)
		agentRead.GET("/profits", AgentListProfits)
		agentRead.GET("/pricing/catalog", AgentGetPricingCatalog)
		agentRead.GET("/sub-agents", AgentListSubAgents)
		agentRead.GET("/sub-agents/:id/wholesale-rules", AgentGetSubAgentWholesaleRules)
		agentRead.GET("/sub-agents/:id/reconcile", AgentGetSubAgentReconcile)
	}

	agentWrite := api.Group("/agent")
	agentWrite.Use(actorFn, middleware.AgentAuth(false))
	{
		agentWrite.POST("/sub-users", AgentCreateSubUser)
		agentWrite.POST("/sub-agents", AgentCreateSubAgent)
		agentWrite.PUT("/sub-agents/:id", AgentUpdateSubAgent)
		agentWrite.PUT("/sub-agents/:id/wholesale-rules", AgentUpdateSubAgentWholesaleRules)
		agentWrite.POST("/sub-agents/:id/transfer", AgentTransferToSubAgent)
		agentWrite.POST("/sub-agents/:id/recall", AgentRecallFromSubAgent)
	}

	return engine
}

func TestAgent3LevelLifecycleIDORPrefixAndGovernance(t *testing.T) {
	f := setupAgent3LevelAPIFixture(t)

	var currentUser *model.User
	engine := build3LevelTestEngine(func(c *gin.Context) {
		if currentUser != nil {
			c.Set("id", currentUser.Id)
			c.Set("username", currentUser.Username)
			c.Set("role", currentUser.Role)
		}
		c.Next()
	})

	// 1. L1 cannot create L2 until Root enables allow_create_sub_agent.
	currentUser = f.l1User
	rec := doJSONReq(engine, http.MethodPost, "/api/agent/sub-agents", "alice.28.al", map[string]any{
		"username":         "bob_l2",
		"password":         "StrongPass123!",
		"email":            "bob@28.al",
		"name":             "Bob L2",
		"subdomain_prefix": "bob",
	}, nil)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// 2. Root enables allow_create_sub_agent on L1 with max_sub_agents omitted -> defaults to 10.
	currentUser = f.rootUser
	rec = doJSONReq(engine, http.MethodPut, fmt.Sprintf("/api/admin/agents/%d", f.l1.ID), "new.28.al", map[string]any{
		"allow_create_sub_agent": 1,
	}, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var updateL1Resp struct {
		Success bool `json:"success"`
		Data    struct {
			AllowCreateSubAgent int `json:"allow_create_sub_agent"`
			MaxSubAgents        int `json:"max_sub_agents"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &updateL1Resp))
	assert.True(t, updateL1Resp.Success)
	assert.Equal(t, 1, updateL1Resp.Data.AllowCreateSubAgent)
	assert.Equal(t, model.DefaultMaxSubAgents, updateL1Resp.Data.MaxSubAgents)

	// 3. L1 creates L2 ("bob") with initial transfer, reserved/duplicate prefix checks, and inversion guard.
	currentUser = f.l1User
	// Reserved prefix rejected (400).
	rec = doJSONReq(engine, http.MethodPost, "/api/agent/sub-agents", "alice.28.al", map[string]any{
		"username":         "bob_reserved",
		"password":         "StrongPass123!",
		"email":            "bob_res@28.al",
		"name":             "Reserved",
		"subdomain_prefix": "admin",
	}, nil)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Wholesale below parent (0.5 < 0.8) rejected (400 AGENT_PRICE_INVERSION).
	rec = doJSONReq(engine, http.MethodPost, "/api/agent/sub-agents", "alice.28.al", map[string]any{
		"username":                "bob_low",
		"password":                "StrongPass123!",
		"email":                   "bob_low@28.al",
		"name":                    "Low",
		"subdomain_prefix":        "boblow",
		"default_wholesale_ratio": "0.5",
	}, nil)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "AGENT_PRICE_INVERSION")

	// Valid L2 creation by L1 (allow_create_sub_agent=1, max_sub_agents omitted -> defaults to 10).
	rec = doJSONReq(engine, http.MethodPost, "/api/agent/sub-agents", "alice.28.al", map[string]any{
		"username":                "bob_l2",
		"password":                "StrongPass123!",
		"email":                   "bob@28.al",
		"name":                    "Bob L2",
		"brand_name":              "Bob Cloud",
		"subdomain_prefix":        "bob",
		"default_wholesale_ratio": "1.0",
		"allowed_models":          []string{"gpt-4o", "gpt-4o-mini"},
		"allowed_groups":          []string{"default"},
		"default_sub_user_group":  "default",
		"allow_create_sub_agent":  1,
		"initial_transfer_quota":  2_000_000,
		"idempotency_key":         "l1-create-l2-idem-0001",
	}, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var createL2Resp struct {
		Success bool `json:"success"`
		Data    struct {
			SubAgent struct {
				ID                  int64  `json:"id"`
				UserID              int    `json:"user_id"`
				Level               int    `json:"level"`
				AllowCreateSubAgent int    `json:"allow_create_sub_agent"`
				MaxSubAgents        int    `json:"max_sub_agents"`
				WalletQuota         int64  `json:"wallet_quota"`
				MaxRecallableQuota  int64  `json:"max_recallable_quota"`
				SubdomainPrefix     string `json:"subdomain_prefix"`
			} `json:"sub_agent"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &createL2Resp))
	require.True(t, createL2Resp.Success)
	l2ID := createL2Resp.Data.SubAgent.ID
	assert.Equal(t, 2, createL2Resp.Data.SubAgent.Level)
	assert.Equal(t, 1, createL2Resp.Data.SubAgent.AllowCreateSubAgent)
	assert.Equal(t, model.DefaultMaxSubAgents, createL2Resp.Data.SubAgent.MaxSubAgents)
	assert.Equal(t, int64(2_000_000), createL2Resp.Data.SubAgent.WalletQuota)
	assert.Equal(t, int64(2_000_000), createL2Resp.Data.SubAgent.MaxRecallableQuota)

	l2User, err := model.GetUserById(createL2Resp.Data.SubAgent.UserID, false)
	require.NoError(t, err)

	// Duplicate prefix rejected (409).
	rec = doJSONReq(engine, http.MethodPost, "/api/agent/sub-agents", "alice.28.al", map[string]any{
		"username":         "bob_dup",
		"password":         "StrongPass123!",
		"email":            "bobdup@28.al",
		"name":             "Bob Dup",
		"subdomain_prefix": "bob",
	}, nil)
	assert.Equal(t, http.StatusConflict, rec.Code)

	// 4. Prefix governance: L1 blocked (403) from changing L2's subdomain_prefix; Root CAN change it.
	rec = doJSONReq(engine, http.MethodPut, fmt.Sprintf("/api/agent/sub-agents/%d", l2ID), "alice.28.al", map[string]any{
		"subdomain_prefix": "bob-hijack",
	}, nil)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	currentUser = f.rootUser
	rec = doJSONReq(engine, http.MethodPut, fmt.Sprintf("/api/admin/agents/%d", l2ID), "new.28.al", map[string]any{
		"subdomain_prefix": "bob-renamed",
	}, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	// Rename back to "bob" for clarity.
	rec = doJSONReq(engine, http.MethodPut, fmt.Sprintf("/api/admin/agents/%d", l2ID), "new.28.al", map[string]any{
		"subdomain_prefix": "bob",
	}, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	// 5. Enforce max_sub_agents cap: set L2 cap to 1, L2 creates L3 ("carol"), second L3 fails (400).
	currentUser = f.l1User
	rec = doJSONReq(engine, http.MethodPut, fmt.Sprintf("/api/agent/sub-agents/%d", l2ID), "alice.28.al", map[string]any{
		"max_sub_agents": 1,
	}, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	currentUser = l2User
	rec = doJSONReq(engine, http.MethodPost, "/api/agent/sub-agents", "bob.28.al", map[string]any{
		"username":                "carol_l3",
		"password":                "StrongPass123!",
		"email":                   "carol@28.al",
		"name":                    "Carol L3",
		"brand_name":              "Carol Cloud",
		"subdomain_prefix":        "carol",
		"default_wholesale_ratio": "1.2",
		"allowed_models":          []string{"gpt-4o"},
		"allowed_groups":          []string{"default"},
		"allow_create_sub_agent":  1, // Must be force-locked to 0 for L3!
		"max_sub_agents":          5, // Must be force-locked to 0 for L3!
		"initial_transfer_quota":  500_000,
		"idempotency_key":         "l2-create-l3-idem-0001",
	}, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var createL3Resp struct {
		Success bool `json:"success"`
		Data    struct {
			SubAgent struct {
				ID                  int64 `json:"id"`
				UserID              int   `json:"user_id"`
				Level               int   `json:"level"`
				AllowCreateSubAgent int   `json:"allow_create_sub_agent"`
				MaxSubAgents        int   `json:"max_sub_agents"`
			} `json:"sub_agent"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &createL3Resp))
	l3ID := createL3Resp.Data.SubAgent.ID
	assert.Equal(t, 3, createL3Resp.Data.SubAgent.Level)
	assert.Equal(t, 0, createL3Resp.Data.SubAgent.AllowCreateSubAgent, "L3 allow_create_sub_agent must be forced 0")
	assert.Equal(t, 0, createL3Resp.Data.SubAgent.MaxSubAgents, "L3 max_sub_agents must be forced 0")

	// Second L3 hits max_sub_agents=1 cap (400).
	rec = doJSONReq(engine, http.MethodPost, "/api/agent/sub-agents", "bob.28.al", map[string]any{
		"username":         "carol_second",
		"password":         "StrongPass123!",
		"email":            "carol2@28.al",
		"name":             "Carol 2",
		"subdomain_prefix": "carol2",
	}, nil)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	l3User, err := model.GetUserById(createL3Resp.Data.SubAgent.UserID, false)
	require.NoError(t, err)

	// 6. L3 is strictly forbidden (403) on ALL /api/agent/sub-agents/* endpoints (no L4).
	currentUser = l3User
	rec = doJSONReq(engine, http.MethodGet, "/api/agent/sub-agents", "carol.28.al", nil, nil)
	assert.Equal(t, http.StatusForbidden, rec.Code)
	rec = doJSONReq(engine, http.MethodPost, "/api/agent/sub-agents", "carol.28.al", map[string]any{
		"username":         "dave_l4",
		"password":         "StrongPass123!",
		"email":            "dave@28.al",
		"name":             "Dave L4",
		"subdomain_prefix": "dave",
	}, nil)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// Root also cannot enable allow_create_sub_agent on L3 (400).
	currentUser = f.rootUser
	rec = doJSONReq(engine, http.MethodPut, fmt.Sprintf("/api/admin/agents/%d", l3ID), "new.28.al", map[string]any{
		"allow_create_sub_agent": 1,
	}, nil)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// 7. Strict IDOR & grandparent-skip check: L1 cannot access or mutate L3 directly (404).
	currentUser = f.l1User
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodPut, fmt.Sprintf("/api/agent/sub-agents/%d", l3ID), map[string]any{"name": "Hack"}},
		{http.MethodGet, fmt.Sprintf("/api/agent/sub-agents/%d/wholesale-rules", l3ID), nil},
		{http.MethodPut, fmt.Sprintf("/api/agent/sub-agents/%d/wholesale-rules", l3ID), map[string]any{"rules": []any{}}},
		{http.MethodPost, fmt.Sprintf("/api/agent/sub-agents/%d/transfer", l3ID), map[string]any{"amount": 1000, "idempotency_key": "idor-xfer-0001"}},
		{http.MethodPost, fmt.Sprintf("/api/agent/sub-agents/%d/recall", l3ID), map[string]any{"amount": 1000, "idempotency_key": "idor-recl-0001"}},
		{http.MethodGet, fmt.Sprintf("/api/agent/sub-agents/%d/reconcile", l3ID), nil},
	} {
		rec = doJSONReq(engine, tc.method, tc.path, "alice.28.al", tc.body, nil)
		assert.Equal(t, http.StatusNotFound, rec.Code, "L1 must be blocked from %s %s", tc.method, tc.path)
	}

	// 8. L1 lists direct sub-agents: sees L2 with direct_sub_agent_count == 1, NOT L3 directly.
	rec = doJSONReq(engine, http.MethodGet, "/api/agent/sub-agents", "alice.28.al", nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var listSubResp struct {
		Success bool `json:"success"`
		Data    struct {
			Total int `json:"total"`
			Items []struct {
				ID                  int64 `json:"id"`
				DirectSubAgentCount int64 `json:"direct_sub_agent_count"`
				MaxRecallableQuota  int64 `json:"max_recallable_quota"`
			} `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &listSubResp))
	assert.Equal(t, 1, listSubResp.Data.Total)
	require.Len(t, listSubResp.Data.Items, 1)
	assert.Equal(t, l2ID, listSubResp.Data.Items[0].ID)
	assert.Equal(t, int64(1), listSubResp.Data.Items[0].DirectSubAgentCount)

	// 9. P0-1: Parent->Child wholesale rules & pricing extraction oracle defense + P1-3 catalog cost_floor_triggered.
	// Seed a private retail pricing template on L2 so we can verify L1 NEVER sees L2's template or L3's W3.
	secretTpl, err := model.CreateAgentPricingTemplateTx(l2ID, "VIP-Secret-Customer", "Private L2 tier", decimal.RequireFromString("1.1"), false)
	require.NoError(t, err)
	require.NoError(t, model.ReplaceAgentPriceRulesTx(model.AgentPriceScopeRetail, l2ID, secretTpl.ID, []model.AgentPriceRule{
		{ModelName: "gpt-4o", RuleType: model.AgentPriceRuleTypeRatio, RuleValue: "1.300000", Enabled: 1},
	}, l2User.Id))
	_ = service.InvalidateAgentPricingCache(t.Context())

	rec = doJSONReq(engine, http.MethodPut, fmt.Sprintf("/api/agent/sub-agents/%d/wholesale-rules", l2ID), "alice.28.al", map[string]any{
		"rules": []map[string]any{
			{"model_name": "gpt-4o", "rule_type": "ratio", "rule_value": "0.5"}, // Below L1's 0.8
		},
	}, nil)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "AGENT_PRICE_INVERSION")

	// Raise L2 wholesale for gpt-4o to 1.5 (above L2's 1.3 retail & L3's 1.2 wholesale):
	// P0-1: MUST return has_downstream_inversions=true and EMPTY inversion_warnings (ZERO oracle leak!).
	rec = doJSONReq(engine, http.MethodPut, fmt.Sprintf("/api/agent/sub-agents/%d/wholesale-rules", l2ID), "alice.28.al", map[string]any{
		"rules": []map[string]any{
			{"model_name": "gpt-4o", "rule_type": "ratio", "rule_value": "1.5"},
		},
	}, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var wsResp struct {
		Success bool `json:"success"`
		Data    struct {
			HasDownstreamInversions bool                                 `json:"has_downstream_inversions"`
			InversionWarnings       []service.AgentPriceInversionWarning `json:"inversion_warnings"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &wsResp))
	assert.True(t, wsResp.Data.HasDownstreamInversions)
	assert.Empty(t, wsResp.Data.InversionWarnings, "parent->child wholesale update must not return detailed inversion_warnings oracle")
	assert.NotContains(t, rec.Body.String(), "VIP-Secret-Customer", "must not leak L2 retail template name")
	assert.NotContains(t, rec.Body.String(), "1.300000", "must not leak L2 retail_eff")
	assert.NotContains(t, rec.Body.String(), "1.200000", "must not leak grandchild L3 W3")

	// P0-1 Oracle Attack Probe: L1 temporarily sets L2 default_wholesale_ratio="100" via PUT /sub-agents/:id.
	rec = doJSONReq(engine, http.MethodPut, fmt.Sprintf("/api/agent/sub-agents/%d", l2ID), "alice.28.al", map[string]any{
		"default_wholesale_ratio": "100",
	}, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var oracleResp struct {
		Success bool `json:"success"`
		Data    struct {
			HasDownstreamInversions bool                                 `json:"has_downstream_inversions"`
			InversionWarnings       []service.AgentPriceInversionWarning `json:"inversion_warnings"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &oracleResp))
	assert.True(t, oracleResp.Data.HasDownstreamInversions)
	assert.Empty(t, oracleResp.Data.InversionWarnings)
	assert.NotContains(t, rec.Body.String(), "VIP-Secret-Customer")
	assert.NotContains(t, rec.Body.String(), "1.300000")
	assert.NotContains(t, rec.Body.String(), "1.200000")
	// Restore L2 default_wholesale_ratio to 1.0.
	rec = doJSONReq(engine, http.MethodPut, fmt.Sprintf("/api/agent/sub-agents/%d", l2ID), "alice.28.al", map[string]any{
		"default_wholesale_ratio": "1.0",
	}, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	// Verify L3's /api/agent/pricing/catalog flags cost_floor_triggered=true for gpt-4o,
	// AND P1-3: L1's own catalog MUST report cost_floor_triggered=false even when child L2 has inverted default ratio!
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"gpt-4o": 1.25}`))
	model.InvalidatePricingCache()
	currentUser = l3User
	rec = doJSONReq(engine, http.MethodGet, "/api/agent/pricing/catalog", "carol.28.al", nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var catResp struct {
		Success bool `json:"success"`
		Data    struct {
			Items []struct {
				ModelName          string `json:"model_name"`
				WholesaleEffRatio  string `json:"wholesale_eff_ratio"`
				CostFloorTriggered bool   `json:"cost_floor_triggered"`
			} `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &catResp))
	foundGPT4o := false
	for _, it := range catResp.Data.Items {
		if it.ModelName == "gpt-4o" {
			foundGPT4o = true
			assert.Equal(t, "1.500000", it.WholesaleEffRatio)
			assert.True(t, it.CostFloorTriggered)
		}
	}
	assert.True(t, foundGPT4o, "gpt-4o should appear in L3 pricing catalog")

	// P1-3: Raise L1 default wholesale ratio to 1.1 (above L2's 1.0, creating child L2 default inversion "*"
	// while L1's own default markup template remains healthy) -> L1 catalog MUST NOT flag cost_floor_triggered!
	currentUser = f.rootUser
	rec = doJSONReq(engine, http.MethodPut, fmt.Sprintf("/api/admin/agents/%d", f.l1.ID), "new.28.al", map[string]any{
		"default_wholesale_ratio": "1.1",
	}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	currentUser = f.l1User
	rec = doJSONReq(engine, http.MethodGet, "/api/agent/pricing/catalog", "alice.28.al", nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var l1CatResp struct {
		Success bool `json:"success"`
		Data    struct {
			Items []struct {
				ModelName          string `json:"model_name"`
				CostFloorTriggered bool   `json:"cost_floor_triggered"`
			} `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &l1CatResp))
	for _, it := range l1CatResp.Data.Items {
		assert.False(t, it.CostFloorTriggered, "L1 catalog model %s must not inherit child L2 wholesale inversion", it.ModelName)
	}
	// Restore L1 default wholesale ratio back to 0.8.
	currentUser = f.rootUser
	rec = doJSONReq(engine, http.MethodPut, fmt.Sprintf("/api/admin/agents/%d", f.l1.ID), "new.28.al", map[string]any{
		"default_wholesale_ratio": "0.8",
	}, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	// 9b. P0-2: Bounded max_sub_agents (1 <= child <= min(parent.MaxSubAgents, 100)) & Root revocation enforcement.
	currentUser = f.l1User
	// L1 has max_sub_agents=10: granting L2 max_sub_agents=11 on PUT or POST must fail (400).
	rec = doJSONReq(engine, http.MethodPut, fmt.Sprintf("/api/agent/sub-agents/%d", l2ID), "alice.28.al", map[string]any{
		"max_sub_agents": 11,
	}, nil)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	rec = doJSONReq(engine, http.MethodPost, "/api/agent/sub-agents", "alice.28.al", map[string]any{
		"username":               "bob_overcap",
		"password":               "StrongPass123!",
		"email":                  "bob_overcap@28.al",
		"name":                   "Overcap",
		"subdomain_prefix":       "bobover",
		"allow_create_sub_agent": 1,
		"max_sub_agents":         1000,
	}, nil)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Even if Root raises L1 max_sub_agents=200, parent-assigned cap is still hard-bounded <= 100.
	currentUser = f.rootUser
	rec = doJSONReq(engine, http.MethodPut, fmt.Sprintf("/api/admin/agents/%d", f.l1.ID), "new.28.al", map[string]any{
		"max_sub_agents": 200,
	}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	currentUser = f.l1User
	rec = doJSONReq(engine, http.MethodPut, fmt.Sprintf("/api/agent/sub-agents/%d", l2ID), "alice.28.al", map[string]any{
		"max_sub_agents": 101,
	}, nil)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	rec = doJSONReq(engine, http.MethodPut, fmt.Sprintf("/api/agent/sub-agents/%d", l2ID), "alice.28.al", map[string]any{
		"max_sub_agents": 5,
	}, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	// Root revokes L1 allow_create_sub_agent = 0:
	// L1 MUST be blocked (403) from enabling allow_create_sub_agent=1 OR raising max_sub_agents on existing L2,
	// while still allowed (200) to lower max_sub_agents or disable allow_create_sub_agent=0!
	currentUser = f.rootUser
	rec = doJSONReq(engine, http.MethodPut, fmt.Sprintf("/api/admin/agents/%d", f.l1.ID), "new.28.al", map[string]any{
		"allow_create_sub_agent": 0,
	}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	currentUser = f.l1User
	rec = doJSONReq(engine, http.MethodPut, fmt.Sprintf("/api/agent/sub-agents/%d", l2ID), "alice.28.al", map[string]any{
		"allow_create_sub_agent": 1,
	}, nil)
	assert.Equal(t, http.StatusForbidden, rec.Code, "revoked L1 must not enable allow_create_sub_agent on existing L2")
	rec = doJSONReq(engine, http.MethodPut, fmt.Sprintf("/api/agent/sub-agents/%d", l2ID), "alice.28.al", map[string]any{
		"max_sub_agents": 6,
	}, nil)
	assert.Equal(t, http.StatusForbidden, rec.Code, "revoked L1 must not increase max_sub_agents on existing L2")
	// Lowering max_sub_agents and disabling allow_create_sub_agent=0 remains allowed.
	rec = doJSONReq(engine, http.MethodPut, fmt.Sprintf("/api/agent/sub-agents/%d", l2ID), "alice.28.al", map[string]any{
		"allow_create_sub_agent": 0,
		"max_sub_agents":         1,
	}, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	// 10. Parent->Child transfer, idempotent replay, anti-cashout recall cap, ledger enrichment, and reconcile.
	currentUser = f.l1User
	rec = doJSONReq(engine, http.MethodPost, fmt.Sprintf("/api/agent/sub-agents/%d/transfer", l2ID), "alice.28.al", map[string]any{
		"amount":          300_000,
		"idempotency_key": "l1-xfer-l2-0001",
		"remark":          "top up L2",
	}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	// Replay same idempotency key -> replayed=true, no double debit.
	rec = doJSONReq(engine, http.MethodPost, fmt.Sprintf("/api/agent/sub-agents/%d/transfer", l2ID), "alice.28.al", map[string]any{
		"amount":          300_000,
		"idempotency_key": "l1-xfer-l2-0001",
		"remark":          "top up L2",
	}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"replayed":true`)

	// Simulate L2 online self-funding of 400k (must NOT be recallable by L1!).
	require.NoError(t, f.db.Model(&model.User{}).Where("id = ?", l2User.Id).Update("quota", gorm.Expr("quota + ?", 400_000)).Error)
	require.NoError(t, model.RecordAgentOnlineTopUpInTx(f.db, l2User.Id, 400_000, "stripe", "cs_l2_self_0001", "system"))

	// L2 currently has: 2_000_000 - 500_000 (to L3) + 300_000 (from L1) + 400_000 (online) = 2_200_000.
	// Net transferred by L1->L2 is 2_300_000, so try recalling 2_300_001 -> fails (400 ErrAgentRecallExceedsTransferred).
	rec = doJSONReq(engine, http.MethodPost, fmt.Sprintf("/api/agent/sub-agents/%d/recall", l2ID), "alice.28.al", map[string]any{
		"amount":          2_300_001,
		"idempotency_key": "l1-recall-l2-over",
	}, nil)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Recall 100k succeeds.
	rec = doJSONReq(engine, http.MethodPost, fmt.Sprintf("/api/agent/sub-agents/%d/recall", l2ID), "alice.28.al", map[string]any{
		"amount":          100_000,
		"idempotency_key": "l1-recall-l2-0001",
	}, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	// Verify GET /api/agent/ledger enriches related_agent_name & related_agent_code for L1!
	rec = doJSONReq(engine, http.MethodGet, "/api/agent/ledger", "alice.28.al", nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"related_agent_name":"Bob L2"`)

	// Verify GET /api/agent/sub-agents/:l2_id/reconcile returns Diff === 0!
	rec = doJSONReq(engine, http.MethodGet, fmt.Sprintf("/api/agent/sub-agents/%d/reconcile", l2ID), "alice.28.al", nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var childReconcileResp struct {
		Success bool                         `json:"success"`
		Data    service.AgentReconcileReport `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &childReconcileResp))
	assert.True(t, childReconcileResp.Data.Balanced)
	assert.Equal(t, int64(0), childReconcileResp.Data.Diff)
}

func TestAgent3LevelLoginIsolationSuspendedReadOnlyAndTopUpCascade(t *testing.T) {
	f := setupAgent3LevelAPIFixture(t)

	enable := 1
	_, _, err := model.UpdateAgentTx(f.l1.ID, model.UpdateAgentParams{AllowCreateSubAgent: &enable})
	require.NoError(t, err)

	l2, l2User, _, err := model.CreateChildAgentTx(model.CreateChildAgentParams{
		ParentAgentID:         f.l1.ID,
		Username:              "bob_l2_iso",
		Password:              "StrongPass123!",
		Email:                 "bob_iso@28.al",
		Name:                  "Bob L2",
		SubdomainPrefix:       "bob",
		DefaultWholesaleRatio: decimal.RequireFromString("1.0"),
		AllowCreateSubAgent:   &enable,
		InitialTransferQuota:  1_000_000,
		IdempotencyKey:        "iso-init-l2-0001",
	})
	require.NoError(t, err)

	l3, l3User, _, err := model.CreateChildAgentTx(model.CreateChildAgentParams{
		ParentAgentID:         l2.ID,
		Username:              "carol_l3_iso",
		Password:              "StrongPass123!",
		Email:                 "carol_iso@28.al",
		Name:                  "Carol L3",
		SubdomainPrefix:       "carol",
		DefaultWholesaleRatio: decimal.RequireFromString("1.2"),
		InitialTransferQuota:  400_000,
		IdempotencyKey:        "iso-init-l3-0001",
	})
	require.NoError(t, err)

	sub3User, _, _, err := model.CreateAgentSubUserTx(model.CreateAgentSubUserParams{
		AgentID:              l3.ID,
		Username:             "sub_carol",
		Password:             "StrongPass123!",
		Email:                "subc@carol.test",
		InitialTransferQuota: 100_000,
		IdempotencyKey:       "iso-init-sub3-0001",
		OperatorUserID:       l3User.Id,
		OperatorRole:         "agent",
	})
	require.NoError(t, err)
	_ = service.InvalidateAgentDomainCache(t.Context())

	// 1. Login isolation matrix across new.28.al, alice.28.al, bob.28.al, carol.28.al.
	loginEngine := gin.New()
	loginEngine.Use(middleware.AgentDomainResolver())
	loginEngine.POST("/api/user/login", Login)

	doLogin := func(host, username string) *httptest.ResponseRecorder {
		return doJSONReq(loginEngine, http.MethodPost, "/api/user/login", host, map[string]string{
			"username": username,
			"password": "StrongPass123!",
		}, nil)
	}

	matrix := []struct {
		name     string
		username string
		host     string
		allow    bool
	}{
		// L1: primary + own
		{"L1 on primary", f.l1User.Username, "new.28.al", true},
		{"L1 on alice", f.l1User.Username, "alice.28.al", true},
		{"L1 on bob", f.l1User.Username, "bob.28.al", false},
		{"L1 on carol", f.l1User.Username, "carol.28.al", false},

		// L2: own + direct parent ONLY (NEVER primary!)
		{"L2 on primary", l2User.Username, "new.28.al", false},
		{"L2 on alice (parent)", l2User.Username, "alice.28.al", true},
		{"L2 on bob (own)", l2User.Username, "bob.28.al", true},
		{"L2 on carol (child)", l2User.Username, "carol.28.al", false},

		// L3: own + direct parent ONLY (NEVER primary, NEVER grandparent L1!)
		{"L3 on primary", l3User.Username, "new.28.al", false},
		{"L3 on alice (grandparent)", l3User.Username, "alice.28.al", false},
		{"L3 on bob (parent)", l3User.Username, "bob.28.al", true},
		{"L3 on carol (own)", l3User.Username, "carol.28.al", true},

		// L3 sub-user: carol ONLY
		{"Sub3 on primary", sub3User.Username, "new.28.al", false},
		{"Sub3 on alice", sub3User.Username, "alice.28.al", false},
		{"Sub3 on bob", sub3User.Username, "bob.28.al", false},
		{"Sub3 on carol", sub3User.Username, "carol.28.al", true},
	}

	for _, tc := range matrix {
		t.Run(tc.name, func(t *testing.T) {
			rec := doLogin(tc.host, tc.username)
			require.Equal(t, http.StatusOK, rec.Code)
			var resp struct {
				Success bool   `json:"success"`
				Message string `json:"message"`
			}
			require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp))
			if tc.allow {
				assert.True(t, resp.Success, "expected allow: %s", rec.Body.String())
			} else {
				assert.False(t, resp.Success, "expected deny: %s", rec.Body.String())
				assert.Equal(t, service.AgentLoginErrorMessage, resp.Message, "anti-enumeration message must match upstream")
			}
		})
	}

	// 2. Authenticated cross-domain request returns 401 AUTH_DOMAIN_FORBIDDEN.
	l2Bundle, err := service.CreateLoginSession(l2User.Id, "password", "127.0.0.1", "test-ua")
	require.NoError(t, err)
	authEngine := gin.New()
	authEngine.Use(middleware.AgentDomainResolver())
	authEngine.GET("/api/agent/overview", middleware.UserAuth(), middleware.AgentAuth(true), AgentGetOverview)

	rec := doJSONReq(authEngine, http.MethodGet, "/api/agent/overview", "new.28.al", nil, map[string]string{
		"Authorization": "Bearer " + l2Bundle.AccessToken,
	})
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Contains(t, rec.Body.String(), "AUTH_DOMAIN_FORBIDDEN")

	// 3. Verify BuildSelfAgentInfo 3-level fields for L1, L2, L3.
	l2Info := service.BuildSelfAgentInfo(l2User.Id)
	assert.Equal(t, 2, l2Info["level"])
	assert.Equal(t, f.l1.ID, l2Info["parent_agent_id"])
	assert.Equal(t, "alice", l2Info["parent_prefix"])
	assert.Equal(t, true, l2Info["allow_create_sub_agent"])
	assert.Equal(t, model.DefaultMaxSubAgents, l2Info["max_sub_agents"])
	assert.Equal(t, true, l2Info["allow_self_online_topup"])
	assert.Equal(t, model.AgentStatusActive, l2Info["effective_status"])
	assert.Equal(t, true, l2Info["effective_allow_sub_online_topup"])
	assert.Equal(t, true, l2Info["effective_allow_self_online_topup"])

	l3Info := service.BuildSelfAgentInfo(l3User.Id)
	assert.Equal(t, 3, l3Info["level"])
	assert.Equal(t, l2.ID, l3Info["parent_agent_id"])
	assert.Equal(t, "bob", l3Info["parent_prefix"])
	assert.Equal(t, false, l3Info["allow_create_sub_agent"])

	// 4. Online top-up cascade middleware matrix.
	var topUpActor *model.User
	topUpEngine := gin.New()
	topUpEngine.Use(middleware.AgentDomainResolver())
	topUpEngine.POST("/api/user/topup", func(c *gin.Context) {
		c.Set("id", topUpActor.Id)
		c.Next()
	}, middleware.AllowAgentOrSubUserOnlineTopUp(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"success": true})
	})

	// L2 self online top-up allowed on own subdomain (bob.28.al), blocked on primary & parent (alice.28.al).
	topUpActor = l2User
	assert.Equal(t, http.StatusOK, doJSONReq(topUpEngine, http.MethodPost, "/api/user/topup", "bob.28.al", nil, nil).Code)
	assert.Equal(t, http.StatusForbidden, doJSONReq(topUpEngine, http.MethodPost, "/api/user/topup", "new.28.al", nil, nil).Code)
	assert.Equal(t, http.StatusForbidden, doJSONReq(topUpEngine, http.MethodPost, "/api/user/topup", "alice.28.al", nil, nil).Code)

	// L3 self online top-up allowed on own subdomain (carol.28.al), blocked when L2 sets allow_self_online_topup=false.
	topUpActor = l3User
	assert.Equal(t, http.StatusOK, doJSONReq(topUpEngine, http.MethodPost, "/api/user/topup", "carol.28.al", nil, nil).Code)
	assert.Equal(t, http.StatusForbidden, doJSONReq(topUpEngine, http.MethodPost, "/api/user/topup", "bob.28.al", nil, nil).Code)
	falseVal := false
	trueVal := true
	_, _, err = model.UpdateAgentTx(l3.ID, model.UpdateAgentParams{AllowSelfOnlineTopUp: &falseVal})
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, doJSONReq(topUpEngine, http.MethodPost, "/api/user/topup", "carol.28.al", nil, nil).Code)
	_, _, err = model.UpdateAgentTx(l3.ID, model.UpdateAgentParams{AllowSelfOnlineTopUp: &trueVal})
	require.NoError(t, err)

	// Sub-user under L3 follows L1 && L2 && L3 AND cascade.
	topUpActor = sub3User
	assert.Equal(t, http.StatusOK, doJSONReq(topUpEngine, http.MethodPost, "/api/user/topup", "carol.28.al", nil, nil).Code)
	// Turning off AllowSubOnlineTopUp on L1 blocks L3's sub-user!
	_, _, err = model.UpdateAgentTx(f.l1.ID, model.UpdateAgentParams{AllowSubOnlineTopUp: &falseVal})
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, doJSONReq(topUpEngine, http.MethodPost, "/api/user/topup", "carol.28.al", nil, nil).Code)
	assert.Equal(t, false, service.BuildSelfAgentInfo(sub3User.Id)["effective_allow_sub_online_topup"])
	_, _, err = model.UpdateAgentTx(f.l1.ID, model.UpdateAgentParams{AllowSubOnlineTopUp: &trueVal})
	require.NoError(t, err)
	// Turning off on L2 blocks L3's sub-user!
	_, _, err = model.UpdateAgentTx(l2.ID, model.UpdateAgentParams{AllowSubOnlineTopUp: &falseVal})
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, doJSONReq(topUpEngine, http.MethodPost, "/api/user/topup", "carol.28.al", nil, nil).Code)
	_, _, err = model.UpdateAgentTx(l2.ID, model.UpdateAgentParams{AllowSubOnlineTopUp: &trueVal})
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, doJSONReq(topUpEngine, http.MethodPost, "/api/user/topup", "carol.28.al", nil, nil).Code)

	// 5. Suspended L2: bob.28.al returns 404 AGENT_SITE_UNAVAILABLE, while L2 logs in read-only on alice.28.al!
	suspended := model.AgentStatusSuspended
	_, _, err = model.UpdateAgentTx(l2.ID, model.UpdateAgentParams{Status: &suspended})
	require.NoError(t, err)
	_ = service.InvalidateAgentDomainCache(t.Context())

	rec = doLogin("bob.28.al", l2User.Username)
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Contains(t, rec.Body.String(), "AGENT_SITE_UNAVAILABLE")

	rec = doLogin("alice.28.al", l2User.Username)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"success":true`)

	// Read-only overview succeeds on alice.28.al, while write route returns 403 AGENT_SUSPENDED.
	authEngine.POST("/api/agent/sub-agents", middleware.UserAuth(), middleware.AgentAuth(false), AgentCreateSubAgent)
	rec = doJSONReq(authEngine, http.MethodGet, "/api/agent/overview", "alice.28.al", nil, map[string]string{
		"Authorization": "Bearer " + l2Bundle.AccessToken,
	})
	assert.Equal(t, http.StatusOK, rec.Code)
	rec = doJSONReq(authEngine, http.MethodPost, "/api/agent/sub-agents", "alice.28.al", map[string]any{"name": "Blocked"}, map[string]string{
		"Authorization": "Bearer " + l2Bundle.AccessToken,
	})
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Contains(t, rec.Body.String(), "AGENT_SUSPENDED")
}

func TestAgent3LevelAdminTreePrivacyCascadeDisableAndPATDenied(t *testing.T) {
	f := setupAgent3LevelAPIFixture(t)

	enable := 1
	_, _, err := model.UpdateAgentTx(f.l1.ID, model.UpdateAgentParams{AllowCreateSubAgent: &enable})
	require.NoError(t, err)

	l2, l2User, _, err := model.CreateChildAgentTx(model.CreateChildAgentParams{
		ParentAgentID:         f.l1.ID,
		Username:              "bob_l2_adm",
		Password:              "StrongPass123!",
		Email:                 "bob_adm@28.al",
		Name:                  "Bob L2",
		SubdomainPrefix:       "bob",
		DefaultWholesaleRatio: decimal.RequireFromString("1.0"),
		AllowCreateSubAgent:   &enable,
		InitialTransferQuota:  2_000_000,
		IdempotencyKey:        "adm-init-l2-0001",
	})
	require.NoError(t, err)

	l3, l3User, _, err := model.CreateChildAgentTx(model.CreateChildAgentParams{
		ParentAgentID:         l2.ID,
		Username:              "carol_l3_adm",
		Password:              "StrongPass123!",
		Email:                 "carol_adm@28.al",
		Name:                  "Carol L3",
		SubdomainPrefix:       "carol",
		DefaultWholesaleRatio: decimal.RequireFromString("1.2"),
		InitialTransferQuota:  600_000,
		IdempotencyKey:        "adm-init-l3-0001",
	})
	require.NoError(t, err)

	// Set L3 default template markup to 1.5x (R3 = 1.2 * 1.5 = 1.8).
	_, err = model.UpdateAgentPricingTemplateTx(l3.ID, l3.DefaultTemplateID, "Default", "Default", decimal.RequireFromString("1.5"), nil, 0)
	require.NoError(t, err)
	_ = service.InvalidateAgentPricingCache(t.Context())

	sub3User, _, _, err := model.CreateAgentSubUserTx(model.CreateAgentSubUserParams{
		AgentID:              l3.ID,
		Username:             "end_customer_l3",
		Password:             "StrongPass123!",
		Email:                "endc@carol.test",
		InitialTransferQuota: 200_000,
		IdempotencyKey:       "adm-init-sub3-0001",
		OperatorUserID:       l3User.Id,
		OperatorRole:         "agent",
	})
	require.NoError(t, err)

	var currentUser *model.User
	engine := build3LevelTestEngine(func(c *gin.Context) {
		if currentUser != nil {
			c.Set("id", currentUser.Id)
			c.Set("username", currentUser.Username)
			c.Set("role", currentUser.Role)
		}
		c.Next()
	})

	// 1. Admin GET /api/admin/agents with level, parent_agent_id, root_agent_id filters.
	currentUser = f.rootUser
	rec := doJSONReq(engine, http.MethodGet, fmt.Sprintf("/api/admin/agents?level=2&root_agent_id=%d", f.l1.ID), "new.28.al", nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var adminListResp struct {
		Success bool `json:"success"`
		Data    struct {
			Total int `json:"total"`
			Items []struct {
				ID                   int64  `json:"id"`
				Level                int    `json:"level"`
				ParentAgentID        int64  `json:"parent_agent_id"`
				ParentCode           string `json:"parent_code"`
				ParentName           string `json:"parent_name"`
				DirectSubAgentCount  int64  `json:"direct_sub_agent_count"`
				EffectiveStatus      int    `json:"effective_status"`
				AllowSelfOnlineTopUp bool   `json:"allow_self_online_topup"`
			} `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &adminListResp))
	require.Equal(t, 1, adminListResp.Data.Total)
	assert.Equal(t, l2.ID, adminListResp.Data.Items[0].ID)
	assert.Equal(t, f.l1.Code, adminListResp.Data.Items[0].ParentCode)
	assert.Equal(t, f.l1.Name, adminListResp.Data.Items[0].ParentName)
	assert.Equal(t, int64(1), adminListResp.Data.Items[0].DirectSubAgentCount)
	assert.Equal(t, model.AgentStatusActive, adminListResp.Data.Items[0].EffectiveStatus)
	assert.True(t, adminListResp.Data.Items[0].AllowSelfOnlineTopUp)

	// 2. Admin POST /api/admin/agents/:id/fund is L1-only (400 on L2 and L3!).
	for _, nonL1 := range []*model.Agent{l2, l3} {
		rec = doJSONReq(engine, http.MethodPost, fmt.Sprintf("/api/admin/agents/%d/fund", nonL1.ID), "new.28.al", map[string]any{
			"action":          "fund",
			"amount":          100_000,
			"idempotency_key": fmt.Sprintf("fund-non-l1-%d", nonL1.ID),
		}, nil)
		assert.Equal(t, http.StatusBadRequest, rec.Code, "AdminFundAgent must reject level-%d agent", nonL1.Level)
	}

	// 3. Simulate L3 sub-user consumption -> 3-hop profit waterfall (L1, L2, L3) + settle all.
	chain, err := model.GetAgentAncestorChain(f.db, l3.ID)
	require.NoError(t, err)
	chainSnap, err := service.ResolveAgentPricingChain(chain, l3.DefaultTemplateID, sub3User.Id, "gpt-4o", decimal.NewFromInt(1), false)
	require.NoError(t, err)
	require.Len(t, chainSnap.Hops, 3)

	// Debit sub3User by 18_000 (W1=0.8->8000, W2=1.0->10000, W3=1.2->12000, R3=1.8->18000).
	require.NoError(t, f.db.Model(&model.User{}).Where("id = ?", sub3User.Id).Updates(map[string]any{
		"quota":      gorm.Expr("quota - ?", 18_000),
		"used_quota": gorm.Expr("used_quota + ?", 18_000),
	}).Error)
	consumeCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
	consumeCtx.Set(common.RequestIdKey, "req-3lvl-privacy-0001")
	service.SetAgentPricingChainSnapshot(consumeCtx, chainSnap)
	service.OnConsumeSettled(consumeCtx, sub3User.Id, model.RecordConsumeLogParams{
		ModelName: "gpt-4o",
		Quota:     18_000,
		Group:     "default",
	}, 9001)

	// Verify privacy on GET /api/agent/profits for L1: sub_user_id MUST be 0 AND source_agent_id MUST be
	// scrubbed to child_agent_id (L2.ID, NOT grandchild L3.ID!) in both struct & pricing_snapshot!
	currentUser = f.l1User
	rec = doJSONReq(engine, http.MethodGet, "/api/agent/profits", "alice.28.al", nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var l1ProfitsResp struct {
		Success bool `json:"success"`
		Data    struct {
			Total int `json:"total"`
			Items []struct {
				SubUserID       int    `json:"sub_user_id"`
				SourceAgentID   int64  `json:"source_agent_id"`
				ChildAgentID    int64  `json:"child_agent_id"`
				ChildAgentName  string `json:"child_agent_name"`
				ChildAgentCode  string `json:"child_agent_code"`
				IsLeafHop       int    `json:"is_leaf_hop"`
				ProfitQuota     int64  `json:"profit_quota"`
				PricingSnapshot string `json:"pricing_snapshot"`
			} `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &l1ProfitsResp))
	require.Equal(t, 1, l1ProfitsResp.Data.Total)
	l1Row := l1ProfitsResp.Data.Items[0]
	assert.Equal(t, 0, l1Row.SubUserID, "L1 override profit row must mask indirect sub_user_id to 0")
	assert.Equal(t, l2.ID, l1Row.SourceAgentID, "P1-1: L1 override profit row must scrub source_agent_id to child L2 ID")
	assert.Equal(t, l2.ID, l1Row.ChildAgentID)
	assert.Equal(t, l2.Name, l1Row.ChildAgentName)
	assert.Equal(t, l2.Code, l1Row.ChildAgentCode)
	assert.Equal(t, 0, l1Row.IsLeafHop)
	assert.Equal(t, int64(2_000), l1Row.ProfitQuota)
	assert.NotContains(t, l1Row.PricingSnapshot, fmt.Sprintf(`"sub_user_id":%d`, sub3User.Id), "pricing_snapshot must not leak indirect sub_user_id")
	assert.NotContains(t, l1Row.PricingSnapshot, fmt.Sprintf(`"source_agent_id":%d`, l3.ID), "P1-1: pricing_snapshot must not leak grandchild L3 source_agent_id")
	assert.Contains(t, l1Row.PricingSnapshot, fmt.Sprintf(`"source_agent_id":%d`, l2.ID))

	// Oracle check: filtering L1 profits by L3's sub_user_id returns 0 items.
	rec = doJSONReq(engine, http.MethodGet, fmt.Sprintf("/api/agent/profits?sub_user_id=%d", sub3User.Id), "alice.28.al", nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"total":0`)

	// Verify L2 and L3 profit snapshots NEVER leak L1's W1 ("0.8").
	for _, tc := range []struct {
		name string
		user *model.User
		host string
	}{
		{"L2", l2User, "bob.28.al"},
		{"L3", l3User, "carol.28.al"},
	} {
		currentUser = tc.user
		rec = doJSONReq(engine, http.MethodGet, "/api/agent/profits", tc.host, nil, nil)
		require.Equal(t, http.StatusOK, rec.Code)
		assert.NotContains(t, rec.Body.String(), `"0.8"`, "%s profits must never contain L1 W1", tc.name)
	}

	// P1-2: Async settled task refund on L3's customer creates profit_reversal ledger rows for L1 & L2
	// that MUST hide L3's sub_user_id/sub_username AND block ?sub_user_id= oracle probes!
	require.NoError(t, f.db.Model(&model.User{}).Where("id = ?", sub3User.Id).Updates(map[string]any{
		"quota":      gorm.Expr("quota - ?", 18_000),
		"used_quota": gorm.Expr("used_quota + ?", 18_000),
	}).Error)
	taskCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
	taskCtx.Set(common.RequestIdKey, "req-3lvl-task-refund-0001")
	service.SetAgentPricingChainSnapshot(taskCtx, chainSnap)
	otherTask := model.NewLogOther()
	otherTask.SetPublic("is_task", true)
	otherTask.SetPublic("task_id", "task-p1-2-refund")
	service.SetAgentTaskStatus(taskCtx, model.TaskStatusSubmitted)
	service.OnConsumeSettled(taskCtx, sub3User.Id, model.RecordConsumeLogParams{
		ModelName: "gpt-4o",
		Quota:     18_000,
		Group:     "default",
		Other:     otherTask,
	}, 9002)
	service.OnAgentTaskSucceeded("task-p1-2-refund")

	// Settle all due profits (including the async task).
	require.NoError(t, f.db.Model(&model.AgentProfitRecord{}).Where("1 = 1").Update("settle_after", 0).Error)
	for _, ag := range []*model.Agent{f.l1, l2, l3} {
		_, err := service.SettleDueAgentProfits(ag.ID, 100)
		require.NoError(t, err)
	}

	// Late refund after settlement -> reverses profits across L1, L2, L3 + credits sub3User back!
	require.NoError(t, f.db.Model(&model.User{}).Where("id = ?", sub3User.Id).Updates(map[string]any{
		"quota":      gorm.Expr("quota + ?", 18_000),
		"used_quota": gorm.Expr("used_quota - ?", 18_000),
	}).Error)
	service.OnAgentTaskRefunded("task-p1-2-refund", sub3User.Id, "upstream_failed")

	for _, tc := range []struct {
		name string
		user *model.User
		host string
	}{
		{"L1", f.l1User, "alice.28.al"},
		{"L2", l2User, "bob.28.al"},
	} {
		currentUser = tc.user
		rec = doJSONReq(engine, http.MethodGet, "/api/agent/ledger?type=profit_reversal", tc.host, nil, nil)
		require.Equal(t, http.StatusOK, rec.Code)
		var revLedgerResp struct {
			Success bool `json:"success"`
			Data    struct {
				Total int `json:"total"`
				Items []struct {
					SubUserID      int    `json:"sub_user_id"`
					SubUsername    string `json:"sub_username"`
					RelatedAgentID int64  `json:"related_agent_id"`
				} `json:"items"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &revLedgerResp))
		require.Equal(t, 1, revLedgerResp.Data.Total, "%s should have 1 profit_reversal row", tc.name)
		assert.Equal(t, 0, revLedgerResp.Data.Items[0].SubUserID, "P1-2: %s reversal ledger must mask sub_user_id", tc.name)
		assert.Empty(t, revLedgerResp.Data.Items[0].SubUsername, "P1-2: %s reversal ledger must not leak sub_username", tc.name)
		assert.NotZero(t, revLedgerResp.Data.Items[0].RelatedAgentID)
		assert.NotContains(t, rec.Body.String(), "end_customer_l3")

		// Oracle probe via ?sub_user_id=<sub3User.Id> MUST return 0 items!
		rec = doJSONReq(engine, http.MethodGet, fmt.Sprintf("/api/agent/ledger?sub_user_id=%d", sub3User.Id), tc.host, nil, nil)
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, rec.Body.String(), `"total":0`, "P1-2: %s ?sub_user_id= oracle probe must return 0", tc.name)
	}

	// 4. Verify Admin GET /api/admin/agents/:id/reconcile-tree returns Diff_tree === 0 and 3 balanced nodes!
	currentUser = f.rootUser
	rec = doJSONReq(engine, http.MethodGet, fmt.Sprintf("/api/admin/agents/%d/reconcile-tree", f.l1.ID), "new.28.al", nil, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var treeResp struct {
		Success bool `json:"success"`
		Data    struct {
			RootAgentID int64 `json:"root_agent_id"`
			AgentCount  int   `json:"agent_count"`
			Diff        int64 `json:"diff"`
			Balanced    bool  `json:"balanced"`
			Nodes       []struct {
				AgentID   int64                        `json:"agent_id"`
				Level     int                          `json:"level"`
				Reconcile service.AgentReconcileReport `json:"reconcile"`
			} `json:"nodes"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &treeResp))
	assert.True(t, treeResp.Data.Balanced)
	assert.Equal(t, int64(0), treeResp.Data.Diff)
	assert.Equal(t, 3, treeResp.Data.AgentCount)
	require.Len(t, treeResp.Data.Nodes, 3)
	for _, n := range treeResp.Data.Nodes {
		assert.True(t, n.Reconcile.Balanced, "node agent_id=%d level=%d must balance locally", n.AgentID, n.Level)
		assert.Equal(t, int64(0), n.Reconcile.Diff)
	}

	// Non-L1 agent returns 400 on reconcile-tree.
	rec = doJSONReq(engine, http.MethodGet, fmt.Sprintf("/api/admin/agents/%d/reconcile-tree", l2.ID), "new.28.al", nil, nil)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// 5. Verify PAT is strictly denied (403) on ALL 9 new routes!
	patEngine := gin.New()
	patEngine.Use(middleware.AgentDomainResolver())
	patAPI := patEngine.Group("/api")
	patAPI.GET("/admin/agents/:id/reconcile-tree", middleware.AdminAuth(), AdminGetAgentReconcileTree)
	patAgentRead := patAPI.Group("/agent", middleware.UserAuth(), middleware.AgentAuth(true))
	patAgentRead.GET("/sub-agents", AgentListSubAgents)
	patAgentRead.GET("/sub-agents/:id/wholesale-rules", AgentGetSubAgentWholesaleRules)
	patAgentRead.GET("/sub-agents/:id/reconcile", AgentGetSubAgentReconcile)
	patAgentWrite := patAPI.Group("/agent", middleware.UserAuth(), middleware.AgentAuth(false))
	patAgentWrite.POST("/sub-agents", AgentCreateSubAgent)
	patAgentWrite.PUT("/sub-agents/:id", AgentUpdateSubAgent)
	patAgentWrite.PUT("/sub-agents/:id/wholesale-rules", AgentUpdateSubAgentWholesaleRules)
	patAgentWrite.POST("/sub-agents/:id/transfer", AgentTransferToSubAgent)
	patAgentWrite.POST("/sub-agents/:id/recall", AgentRecallFromSubAgent)

	makePAT := func(user *model.User, scopes []string) string {
		suffix, err := common.GenerateRandomCharsKey(43)
		require.NoError(t, err)
		raw := model.AccessTokenPrefix + suffix
		pat := model.UserAccessToken{
			Name:      "test-pat-" + user.Username,
			TokenHash: model.AccessTokenFingerprint(raw),
			TokenHint: model.AccessTokenHint(raw),
		}
		require.NoError(t, pat.SetScopes(scopes))
		require.NoError(t, model.CreateUserAccessToken(user.Id, &pat, service.AccessTokenMaxPerUser))
		return raw
	}
	rootPAT := makePAT(f.rootUser, []string{"profile:read", "user:read", "user:write"})
	l1PAT := makePAT(f.l1User, []string{"profile:read", "profile:write"})

	patCases := []struct {
		method string
		path   string
		host   string
		pat    string
	}{
		{http.MethodGet, fmt.Sprintf("/api/admin/agents/%d/reconcile-tree", f.l1.ID), "new.28.al", rootPAT},
		{http.MethodGet, "/api/agent/sub-agents", "alice.28.al", l1PAT},
		{http.MethodPost, "/api/agent/sub-agents", "alice.28.al", l1PAT},
		{http.MethodPut, fmt.Sprintf("/api/agent/sub-agents/%d", l2.ID), "alice.28.al", l1PAT},
		{http.MethodGet, fmt.Sprintf("/api/agent/sub-agents/%d/wholesale-rules", l2.ID), "alice.28.al", l1PAT},
		{http.MethodPut, fmt.Sprintf("/api/agent/sub-agents/%d/wholesale-rules", l2.ID), "alice.28.al", l1PAT},
		{http.MethodPost, fmt.Sprintf("/api/agent/sub-agents/%d/transfer", l2.ID), "alice.28.al", l1PAT},
		{http.MethodPost, fmt.Sprintf("/api/agent/sub-agents/%d/recall", l2.ID), "alice.28.al", l1PAT},
		{http.MethodGet, fmt.Sprintf("/api/agent/sub-agents/%d/reconcile", l2.ID), "alice.28.al", l1PAT},
	}
	for _, tc := range patCases {
		rec = doJSONReq(patEngine, tc.method, tc.path, tc.host, map[string]any{}, map[string]string{
			"Authorization": "Bearer " + tc.pat,
		})
		assert.Equal(t, http.StatusForbidden, rec.Code, "PAT must be denied on %s %s", tc.method, tc.path)
	}

	// 6a. P2-5: L1 disabling L2 via PUT /api/agent/sub-agents/:l2_id cascades session revocation across L2, L3, and Sub3
	// while keeping L1's own session active!
	_, err = service.CreateLoginSession(f.l1User.Id, "password", "127.0.0.1", "ua")
	require.NoError(t, err)
	_, err = service.CreateLoginSession(l2User.Id, "password", "127.0.0.1", "ua")
	require.NoError(t, err)
	_, err = service.CreateLoginSession(l3User.Id, "password", "127.0.0.1", "ua")
	require.NoError(t, err)
	_, err = service.CreateLoginSession(sub3User.Id, "password", "127.0.0.1", "ua")
	require.NoError(t, err)

	currentUser = f.l1User
	rec = doJSONReq(engine, http.MethodPut, fmt.Sprintf("/api/agent/sub-agents/%d", l2.ID), "alice.28.al", map[string]any{
		"status": model.AgentStatusDisabled,
	}, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var l1ActiveSessions int64
	require.NoError(t, f.db.Model(&model.UserSession{}).Where("user_id = ? AND revoked_at = 0", f.l1User.Id).Count(&l1ActiveSessions).Error)
	assert.Equal(t, int64(1), l1ActiveSessions, "L1 session must remain active when L1 disables L2")
	for _, uid := range []int{l2User.Id, l3User.Id, sub3User.Id} {
		var activeSessions int64
		require.NoError(t, f.db.Model(&model.UserSession{}).Where("user_id = ? AND revoked_at = 0", uid).Count(&activeSessions).Error)
		assert.Equal(t, int64(0), activeSessions, "user_id=%d sessions must be revoked when L1 disables L2", uid)
	}

	// Re-enable L2 and re-create sessions so we can verify Root disabling L1 cascades across all 4 users.
	currentUser = f.rootUser
	rec = doJSONReq(engine, http.MethodPut, fmt.Sprintf("/api/admin/agents/%d", l2.ID), "new.28.al", map[string]any{
		"status": model.AgentStatusActive,
	}, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	// 6b. Disabling L1 via PUT /api/admin/agents/:l1_id cascades session revocation across L1, L2, L3, and Sub3!
	_, err = service.CreateLoginSession(l2User.Id, "password", "127.0.0.1", "ua")
	require.NoError(t, err)
	_, err = service.CreateLoginSession(l3User.Id, "password", "127.0.0.1", "ua")
	require.NoError(t, err)
	_, err = service.CreateLoginSession(sub3User.Id, "password", "127.0.0.1", "ua")
	require.NoError(t, err)

	currentUser = f.rootUser
	rec = doJSONReq(engine, http.MethodPut, fmt.Sprintf("/api/admin/agents/%d", f.l1.ID), "new.28.al", map[string]any{
		"status": model.AgentStatusDisabled,
	}, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	for _, uid := range []int{f.l1User.Id, l2User.Id, l3User.Id, sub3User.Id} {
		var activeSessions int64
		require.NoError(t, f.db.Model(&model.UserSession{}).
			Where("user_id = ? AND revoked_at = 0", uid).
			Count(&activeSessions).Error)
		assert.Equal(t, int64(0), activeSessions, "user_id=%d sessions must be revoked after L1 disable", uid)
	}

	// Login rejected everywhere for disabled L1/L2/L3.
	assert.Error(t, service.ValidateAgentDomainForContext(&service.AgentDomainContext{Kind: service.DomainKindPrimary}, f.l1User.Id, f.l1User.Role))
	assert.Error(t, service.ValidateAgentDomainForContext(&service.AgentDomainContext{Kind: service.DomainKindAgent, AgentID: f.l1.ID, Status: model.AgentStatusActive}, l2User.Id, l2User.Role))
	assert.Error(t, service.ValidateAgentDomainForContext(&service.AgentDomainContext{Kind: service.DomainKindAgent, AgentID: l2.ID, Status: model.AgentStatusActive}, l3User.Id, l3User.Role))
}
