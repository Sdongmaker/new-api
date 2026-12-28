package controller

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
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

type agentApplicationTestFixture struct {
	db          *gorm.DB
	rootUser    *model.User
	adminUser   *model.User
	directUserA *model.User
	directUserB *model.User
	agentA      *model.Agent
	agentAUser  *model.User
	subAUser    *model.User
}

func setupAgentApplicationFixture(t *testing.T) *agentApplicationTestFixture {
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

	model.DB = db
	model.LOG_DB = db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled = false
	agent_setting.SetConfig(agent_setting.Config{
		Enabled:            true,
		RootDomain:         "28.al",
		PrimaryDomain:      "new.28.al",
		SelfApplyEnabled:   true,
		ApplyCooldownHours: 24,
	})
	_ = service.InvalidateAgentDomainCache(t.Context())

	t.Cleanup(func() {
		model.DB = oldDB
		model.LOG_DB = oldLogDB
		common.RedisEnabled = oldRedis
		agent_setting.SetConfig(oldCfg)
		_ = service.InvalidateAgentDomainCache(t.Context())
	})

	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.UserSession{},
		&model.SystemTask{},
		&model.TopUp{},
		&model.SubscriptionPlan{},
		&model.UserSubscription{},
		&model.SubscriptionOrder{},
		&model.Task{},
		&model.Midjourney{},
		&model.Agent{},
		&model.AgentSubUser{},
		&model.AgentPricingTemplate{},
		&model.AgentPriceRule{},
		&model.AgentLedger{},
		&model.AgentProfitRecord{},
		&model.AgentAuditLog{},
		&model.AgentApplication{},
	))

	pwHash, err := common.HashAccountPassword("StrongPass123!")
	require.NoError(t, err)

	createUser := func(username, email string, role, status, quota, usedQuota int) *model.User {
		u := &model.User{
			Username:    username,
			Password:    pwHash,
			Email:       email,
			DisplayName: username,
			Role:        role,
			Status:      status,
			Quota:       quota,
			UsedQuota:   usedQuota,
			Group:       "default",
			AffCode:     common.GetRandomString(6),
			AuthVersion: 1,
		}
		require.NoError(t, db.Create(u).Error)
		return u
	}

	rootUser := createUser("root_app", "root@28.al", common.RoleRootUser, common.UserStatusEnabled, 0, 0)
	adminUser := createUser("admin_app", "admin@28.al", common.RoleAdminUser, common.UserStatusEnabled, 0, 0)
	directUserA := createUser("direct_a", "direct_a@example.com", common.RoleCommonUser, common.UserStatusEnabled, 200_000, 50_000)
	directUserB := createUser("direct_b", "", common.RoleCommonUser, common.UserStatusEnabled, 0, 0)

	agentA, agentAUser, err := model.CreateAgentTx(model.CreateAgentParams{
		Username:              "existing_agent",
		Password:              "StrongPass123!",
		Email:                 "existing@28.al",
		Name:                  "Existing Agent",
		SubdomainPrefix:       "alice",
		DefaultWholesaleRatio: decimal.RequireFromString("0.8"),
		OperatorUserID:        rootUser.Id,
		OperatorRole:          "root",
	})
	require.NoError(t, err)

	subAUser, _, _, err := model.CreateAgentSubUserTx(model.CreateAgentSubUserParams{
		AgentID:        agentA.ID,
		Username:       "sub_of_alice",
		Password:       "StrongPass123!",
		Email:          "sub@alice.test",
		OperatorUserID: agentAUser.Id,
		OperatorRole:   "agent",
	})
	require.NoError(t, err)
	_ = service.InvalidateAgentDomainCache(t.Context())

	return &agentApplicationTestFixture{
		db:          db,
		rootUser:    rootUser,
		adminUser:   adminUser,
		directUserA: directUserA,
		directUserB: directUserB,
		agentA:      agentA,
		agentAUser:  agentAUser,
		subAUser:    subAUser,
	}
}

func newAgentApplicationTestEngine(user *model.User) *gin.Engine {
	engine := gin.New()
	engine.Use(middleware.AgentDomainResolver())
	engine.Use(func(c *gin.Context) {
		if user != nil {
			c.Set("id", user.Id)
			c.Set("username", user.Username)
			c.Set("role", user.Role)
		}
		c.Next()
	})
	engine.GET("/api/agent/application/eligibility", AgentGetApplicationEligibility)
	engine.GET("/api/agent/application/check-availability", AgentCheckApplicationAvailability)
	engine.GET("/api/agent/application/mine", AgentListMyApplications)
	engine.POST("/api/agent/application", AgentSubmitApplication)
	engine.POST("/api/agent/application/:id/withdraw", AgentWithdrawApplication)
	engine.POST("/api/agent/application/abandon-pending-orders", AgentAbandonPendingOrders)
	engine.GET("/api/admin/agent-applications", AdminListAgentApplications)
	engine.GET("/api/admin/agents", AdminListAgents)
	engine.POST("/api/admin/agents", func(c *gin.Context) {
		if c.GetInt("role") < common.RoleRootUser {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "message": "Root required"})
			return
		}
		AdminCreateAgent(c)
	})
	engine.PUT("/api/admin/agents/:id", func(c *gin.Context) {
		if c.GetInt("role") < common.RoleRootUser {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "message": "Root required"})
			return
		}
		AdminUpdateAgent(c)
	})
	engine.PUT("/api/agent/site-config", middleware.AgentAuth(false), AgentUpdateSiteConfig)
	engine.POST("/api/agent/sub-agents", middleware.AgentAuth(false), AgentCreateSubAgent)
	engine.PUT("/api/agent/sub-agents/:id", middleware.AgentAuth(false), AgentUpdateSubAgent)
	engine.POST("/api/admin/agent-applications/:id/approve", func(c *gin.Context) {
		if c.GetInt("role") < common.RoleRootUser {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "message": "Root required"})
			return
		}
		AdminApproveAgentApplication(c)
	})
	engine.POST("/api/admin/agent-applications/:id/reject", func(c *gin.Context) {
		if c.GetInt("role") < common.RoleRootUser {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "message": "Root required"})
			return
		}
		AdminRejectAgentApplication(c)
	})
	return engine
}

func performAppJSON(engine *gin.Engine, method, path, host string, body any) *httptest.ResponseRecorder {
	var raw []byte
	if body != nil {
		raw, _ = common.Marshal(body)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Host = host
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec
}

func TestAgentApplicationEligibilityAndGuards(t *testing.T) {
	f := setupAgentApplicationFixture(t)

	// 1. Direct user on primary site is eligible.
	rec := performAppJSON(newAgentApplicationTestEngine(f.directUserA), http.MethodGet, "/api/agent/application/eligibility", "new.28.al", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var eligResp struct {
		Success bool                              `json:"success"`
		Data    model.AgentApplicationEligibility `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &eligResp))
	assert.True(t, eligResp.Success)
	assert.True(t, eligResp.Data.Enabled)
	assert.True(t, eligResp.Data.Eligible)
	assert.Equal(t, "28.al", eligResp.Data.RootDomain)
	assert.NotEmpty(t, eligResp.Data.ReservedPrefixes)

	// 2. Agent subdomain requests are strictly blocked with 403 on all 4 user endpoints.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/agent/application/eligibility"},
		{http.MethodGet, "/api/agent/application/mine"},
		{http.MethodPost, "/api/agent/application"},
		{http.MethodPost, "/api/agent/application/1/withdraw"},
	} {
		subRec := performAppJSON(newAgentApplicationTestEngine(f.subAUser), tc.method, tc.path, "alice.28.al", map[string]any{
			"desired_name":   "Sub Brand",
			"desired_prefix": "subbrand",
			"contact_info":   "tg:@sub",
		})
		assert.Equal(t, http.StatusForbidden, subRec.Code, "%s %s on agent subdomain must return 403", tc.method, tc.path)
	}

	// 3. Existing agent, sub-user, and admin cannot apply even on primary site.
	for _, tc := range []struct {
		name     string
		user     *model.User
		wantCode string
	}{
		{"existing agent", f.agentAUser, "ALREADY_AGENT"},
		{"sub user", f.subAUser, "IS_SUB_USER"},
		{"admin role", f.adminUser, "ROLE_NOT_ELIGIBLE"},
	} {
		elig, err := model.CheckAgentApplicationEligibility(tc.user.Id)
		require.NoError(t, err, tc.name)
		assert.False(t, elig.Eligible, tc.name)
		assert.Equal(t, tc.wantCode, elig.ReasonCode, tc.name)
	}

	// 4. Configurable thresholds (min_quota, min_used_quota, require_email, self_apply_enabled).
	prevCfg := agent_setting.GetConfig()
	agent_setting.SetConfig(agent_setting.Config{
		Enabled:            true,
		RootDomain:         "28.al",
		PrimaryDomain:      "new.28.al",
		SelfApplyEnabled:   true,
		ApplyCooldownHours: 24,
		ApplyMinQuota:      500_000,
	})
	elig, err := model.CheckAgentApplicationEligibility(f.directUserA.Id)
	require.NoError(t, err)
	assert.False(t, elig.Eligible)
	assert.Equal(t, "MIN_QUOTA_NOT_MET", elig.ReasonCode)

	agent_setting.SetConfig(agent_setting.Config{
		Enabled:            true,
		RootDomain:         "28.al",
		PrimaryDomain:      "new.28.al",
		SelfApplyEnabled:   true,
		ApplyCooldownHours: 24,
		ApplyMinUsedQuota:  100_000,
	})
	elig, err = model.CheckAgentApplicationEligibility(f.directUserA.Id)
	require.NoError(t, err)
	assert.False(t, elig.Eligible)
	assert.Equal(t, "MIN_USED_QUOTA_NOT_MET", elig.ReasonCode)

	agent_setting.SetConfig(agent_setting.Config{
		Enabled:            true,
		RootDomain:         "28.al",
		PrimaryDomain:      "new.28.al",
		SelfApplyEnabled:   true,
		ApplyCooldownHours: 24,
		ApplyRequireEmail:  true,
	})
	elig, err = model.CheckAgentApplicationEligibility(f.directUserB.Id)
	require.NoError(t, err)
	assert.False(t, elig.Eligible)
	assert.Equal(t, "EMAIL_REQUIRED", elig.ReasonCode)

	agent_setting.SetConfig(agent_setting.Config{
		Enabled:          true,
		RootDomain:       "28.al",
		PrimaryDomain:    "new.28.al",
		SelfApplyEnabled: false,
	})
	elig, err = model.CheckAgentApplicationEligibility(f.directUserA.Id)
	require.NoError(t, err)
	assert.False(t, elig.Enabled)
	assert.False(t, elig.Eligible)
	assert.Equal(t, "SELF_APPLY_DISABLED", elig.ReasonCode)
	recDisabled := performAppJSON(newAgentApplicationTestEngine(f.directUserA), http.MethodPost, "/api/agent/application", "new.28.al", map[string]any{
		"desired_name":   "Brand A",
		"desired_prefix": "branda",
		"contact_info":   "wechat:a",
	})
	assert.Equal(t, http.StatusForbidden, recDisabled.Code)
	agent_setting.SetConfig(prevCfg)

	// 5. Accounting preconditions: negative balance, active subscription, pending top-up, pending subscription order.
	require.NoError(t, f.db.Model(&model.User{}).Where("id = ?", f.directUserB.Id).Update("quota", -100).Error)
	elig, err = model.CheckAgentApplicationEligibility(f.directUserB.Id)
	require.NoError(t, err)
	assert.Equal(t, "NEGATIVE_QUOTA", elig.ReasonCode)
	require.NoError(t, f.db.Model(&model.User{}).Where("id = ?", f.directUserB.Id).Update("quota", 0).Error)

	now := common.GetTimestamp()
	activeSub := &model.UserSubscription{
		UserId:    f.directUserB.Id,
		PlanId:    1,
		Status:    "active",
		StartTime: now - 60,
		EndTime:   now + 3600,
	}
	require.NoError(t, f.db.Create(activeSub).Error)
	elig, err = model.CheckAgentApplicationEligibility(f.directUserB.Id)
	require.NoError(t, err)
	assert.Equal(t, "ACTIVE_SUBSCRIPTION", elig.ReasonCode)
	require.NoError(t, f.db.Delete(activeSub).Error)

	pendingTopUp := &model.TopUp{
		UserId:     f.directUserB.Id,
		Amount:     10,
		TradeNo:    "TU-PENDING-1",
		CreateTime: now,
		Status:     common.TopUpStatusPending,
	}
	require.NoError(t, f.db.Create(pendingTopUp).Error)
	elig, err = model.CheckAgentApplicationEligibility(f.directUserB.Id)
	require.NoError(t, err)
	assert.Equal(t, "PENDING_TOP_UP", elig.ReasonCode)
	require.NoError(t, f.db.Delete(pendingTopUp).Error)

	pendingSubOrder := &model.SubscriptionOrder{
		UserId:     f.directUserB.Id,
		PlanId:     1,
		TradeNo:    "SO-PENDING-1",
		Status:     common.TopUpStatusPending,
		CreateTime: now,
	}
	require.NoError(t, f.db.Create(pendingSubOrder).Error)
	elig, err = model.CheckAgentApplicationEligibility(f.directUserB.Id)
	require.NoError(t, err)
	assert.Equal(t, "PENDING_SUBSCRIPTION_ORDER", elig.ReasonCode)
	require.NoError(t, f.db.Delete(pendingSubOrder).Error)
}

func TestAgentApplicationLifecycleConcurrencyCooldownAndIDOR(t *testing.T) {
	f := setupAgentApplicationFixture(t)

	// Prefix validation: reserved prefix and active-agent prefix are rejected.
	recReserved := performAppJSON(newAgentApplicationTestEngine(f.directUserA), http.MethodPost, "/api/agent/application", "new.28.al", map[string]any{
		"desired_name":   "Admin Brand",
		"desired_prefix": "admin",
		"contact_info":   "tg:@a",
	})
	assert.Equal(t, http.StatusBadRequest, recReserved.Code)

	recTaken := performAppJSON(newAgentApplicationTestEngine(f.directUserA), http.MethodPost, "/api/agent/application", "new.28.al", map[string]any{
		"desired_name":   "Alice Clone",
		"desired_prefix": "alice",
		"contact_info":   "tg:@a",
	})
	assert.Equal(t, http.StatusConflict, recTaken.Code)

	// Concurrent duplicate submissions by the same user: exactly 1 succeeds, others get conflict.
	var successCount atomic.Int32
	var conflictCount atomic.Int32
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			_, err := model.SubmitAgentApplicationTx(model.SubmitAgentApplicationParams{
				UserID:        f.directUserA.Id,
				DesiredName:   "Studio Alpha",
				DesiredPrefix: "studio-alpha",
				ContactInfo:   "wechat:alpha_owner",
				ApplyReason:   "Image generation reseller",
			})
			if err == nil {
				successCount.Add(1)
			} else if err == model.ErrAgentApplicationPendingExists {
				conflictCount.Add(1)
			}
		})
	}
	wg.Wait()
	assert.Equal(t, int32(1), successCount.Load())
	assert.Equal(t, int32(5), conflictCount.Load())

	// Pending prefix IS now reserved against other pending applications: directUserB
	// gets 409 AGENT_PREFIX_PENDING_CONFLICT with field "desired_prefix".
	recBConflict := performAppJSON(newAgentApplicationTestEngine(f.directUserB), http.MethodPost, "/api/agent/application", "new.28.al", map[string]any{
		"desired_name":   "Studio B",
		"desired_prefix": "STUDIO-ALPHA",
		"contact_info":   "tg:@studio_b",
		"apply_reason":   "Design agency",
	})
	require.Equal(t, http.StatusConflict, recBConflict.Code)
	assert.Contains(t, recBConflict.Body.String(), `"code":"AGENT_PREFIX_PENDING_CONFLICT"`)
	assert.Contains(t, recBConflict.Body.String(), `"field":"desired_prefix"`)

	// directUserB submits with a distinct prefix/name/brand -> succeeds.
	recB := performAppJSON(newAgentApplicationTestEngine(f.directUserB), http.MethodPost, "/api/agent/application", "new.28.al", map[string]any{
		"desired_name":   "Studio B",
		"desired_prefix": "studiob-temp",
		"contact_info":   "tg:@studio_b",
		"apply_reason":   "Design agency",
	})
	require.Equal(t, http.StatusOK, recB.Code)
	var bResp struct {
		Success bool                   `json:"success"`
		Data    model.AgentApplication `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recB.Body.Bytes(), &bResp))
	require.True(t, bResp.Success)
	appBID := bResp.Data.ID

	// IDOR check: directUserA cannot withdraw directUserB's application (returns 404).
	idorRec := performAppJSON(newAgentApplicationTestEngine(f.directUserA), http.MethodPost, fmt.Sprintf("/api/agent/application/%d/withdraw", appBID), "new.28.al", nil)
	assert.Equal(t, http.StatusNotFound, idorRec.Code)

	// directUserB withdraws their own application -> succeeds, writes audit log, and can reapply immediately.
	withdrawRec := performAppJSON(newAgentApplicationTestEngine(f.directUserB), http.MethodPost, fmt.Sprintf("/api/agent/application/%d/withdraw", appBID), "new.28.al", nil)
	require.Equal(t, http.StatusOK, withdrawRec.Code)
	var withdrawAuditCount int64
	require.NoError(t, f.db.Model(&model.AgentAuditLog{}).Where("action = ?", "agent_application.withdraw").Count(&withdrawAuditCount).Error)
	assert.Equal(t, int64(1), withdrawAuditCount)

	// Re-withdrawing returns 409.
	reWithdrawRec := performAppJSON(newAgentApplicationTestEngine(f.directUserB), http.MethodPost, fmt.Sprintf("/api/agent/application/%d/withdraw", appBID), "new.28.al", nil)
	assert.Equal(t, http.StatusConflict, reWithdrawRec.Code)

	// directUserB reapplies -> Root rejects -> cooldown blocks immediate resubmit -> after cooldown expires, resubmit succeeds.
	reapplyRec := performAppJSON(newAgentApplicationTestEngine(f.directUserB), http.MethodPost, "/api/agent/application", "new.28.al", map[string]any{
		"desired_name":   "Studio B Retry",
		"desired_prefix": "studiob",
		"contact_info":   "tg:@studio_b",
	})
	require.Equal(t, http.StatusOK, reapplyRec.Code)
	require.NoError(t, common.Unmarshal(reapplyRec.Body.Bytes(), &bResp))
	appB2ID := bResp.Data.ID

	// Non-root admin gets 403 on reject, Root succeeds.
	adminRejectRec := performAppJSON(newAgentApplicationTestEngine(f.adminUser), http.MethodPost, fmt.Sprintf("/api/admin/agent-applications/%d/reject", appB2ID), "new.28.al", map[string]any{
		"review_remark": "Not allowed",
	})
	assert.Equal(t, http.StatusForbidden, adminRejectRec.Code)

	rootRejectRec := performAppJSON(newAgentApplicationTestEngine(f.rootUser), http.MethodPost, fmt.Sprintf("/api/admin/agent-applications/%d/reject", appB2ID), "new.28.al", map[string]any{
		"review_remark": "Please provide more details",
	})
	require.Equal(t, http.StatusOK, rootRejectRec.Code)

	// Eligibility shows REJECT_COOLDOWN with cooldown_until > now, submit returns 429.
	eligB, err := model.CheckAgentApplicationEligibility(f.directUserB.Id)
	require.NoError(t, err)
	assert.False(t, eligB.Eligible)
	assert.Equal(t, "REJECT_COOLDOWN", eligB.ReasonCode)
	assert.Greater(t, eligB.CooldownUntil, common.GetTimestamp())

	cooldownRec := performAppJSON(newAgentApplicationTestEngine(f.directUserB), http.MethodPost, "/api/agent/application", "new.28.al", map[string]any{
		"desired_name":   "Studio B Too Soon",
		"desired_prefix": "studiob2",
		"contact_info":   "tg:@studio_b",
	})
	assert.Equal(t, http.StatusTooManyRequests, cooldownRec.Code)

	// Move reviewed_at past 24h cooldown -> user becomes eligible again.
	require.NoError(t, f.db.Model(&model.AgentApplication{}).Where("id = ?", appB2ID).Update("reviewed_at", common.GetTimestamp()-25*3600).Error)
	eligB, err = model.CheckAgentApplicationEligibility(f.directUserB.Id)
	require.NoError(t, err)
	assert.True(t, eligB.Eligible)
}

func TestAgentApplicationAtomicApproveFundingReconcileAndConcurrentDoubleApprove(t *testing.T) {
	f := setupAgentApplicationFixture(t)

	// directUserA (with 200,000 existing positive balance) submits an application.
	appA, err := model.SubmitAgentApplicationTx(model.SubmitAgentApplicationParams{
		UserID:        f.directUserA.Id,
		DesiredName:   "Pixel Pro",
		DesiredPrefix: "pixelpro",
		ContactInfo:   "wechat:pixelpro",
		ApplyReason:   "AI image studio",
	})
	require.NoError(t, err)

	// Admin (non-root) can list applications and sees pending_count == 1.
	listRec := performAppJSON(newAgentApplicationTestEngine(f.adminUser), http.MethodGet, "/api/admin/agent-applications?status=pending", "new.28.al", nil)
	require.Equal(t, http.StatusOK, listRec.Code)
	var listResp struct {
		Success bool `json:"success"`
		Data    struct {
			Total        int64                       `json:"total"`
			PendingCount int64                       `json:"pending_count"`
			Items        []model.AgentApplicationRow `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(listRec.Body.Bytes(), &listResp))
	assert.True(t, listResp.Success)
	assert.Equal(t, int64(1), listResp.Data.PendingCount)
	require.Len(t, listResp.Data.Items, 1)
	assert.Equal(t, f.directUserA.Username, listResp.Data.Items[0].Username)
	assert.Equal(t, int64(200_000), listResp.Data.Items[0].UserQuota)

	// Test idempotency key conflict rollback: seed a ledger with an existing key and try approving with it.
	_, _, err = model.PlatformFundAgentTx(f.agentA.ID, "fund", 100_000, "conflict-idem-key-1234", f.rootUser.Id, "root", "seed")
	require.NoError(t, err)

	conflictRec := performAppJSON(newAgentApplicationTestEngine(f.rootUser), http.MethodPost, fmt.Sprintf("/api/admin/agent-applications/%d/approve", appA.ID), "new.28.al", map[string]any{
		"name":                    "Pixel Pro",
		"subdomain_prefix":        "pixel-final",
		"default_wholesale_ratio": "0.75",
		"allowed_models":          []string{"gpt-image-1"},
		"allowed_groups":          []string{"default"},
		"max_sub_users":           300,
		"initial_fund_quota":      500_000,
		"idempotency_key":         "conflict-idem-key-1234",
		"review_remark":           "Welcome",
	})
	assert.Equal(t, http.StatusConflict, conflictRec.Code)
	// Confirm full rollback: application is still pending and no agent exists for directUserA.
	var appCheck model.AgentApplication
	require.NoError(t, f.db.First(&appCheck, appA.ID).Error)
	assert.Equal(t, model.AgentApplicationStatusPending, appCheck.Status)
	_, err = model.GetAgentByUserID(f.directUserA.Id)
	assert.ErrorIs(t, err, model.ErrAgentNotFound)

	// Concurrent double approval: exactly 1 succeeds, all 4 losers get 409 with exact
	// "Agent application has already been processed" (never rewritten to subdomain taken).
	var okCount atomic.Int32
	var conflictApproveCount atomic.Int32
	var wrongConflictMsgCount atomic.Int32
	var wg sync.WaitGroup
	for i := range 5 {
		idx := i
		wg.Go(func() {
			rec := performAppJSON(newAgentApplicationTestEngine(f.rootUser), http.MethodPost, fmt.Sprintf("/api/admin/agent-applications/%d/approve", appA.ID), "new.28.al", map[string]any{
				"name":                    "Pixel Pro",
				"subdomain_prefix":        "pixel-final",
				"brand_name":              "Pixel Studio",
				"default_wholesale_ratio": "0.75",
				"allowed_models":          []string{"gpt-image-1", "flux-pro"},
				"allowed_groups":          []string{"default"},
				"max_sub_users":           300,
				"initial_fund_quota":      500_000,
				"idempotency_key":         fmt.Sprintf("approve-pixel-%d-unique", idx),
				"review_remark":           "Approved with 0.75x wholesale",
			})
			switch rec.Code {
			case http.StatusOK:
				okCount.Add(1)
			case http.StatusConflict:
				conflictApproveCount.Add(1)
				if !bytes.Contains(rec.Body.Bytes(), []byte("Agent application has already been processed")) {
					wrongConflictMsgCount.Add(1)
				}
			}
		})
	}
	wg.Wait()
	assert.Equal(t, int32(1), okCount.Load())
	assert.Equal(t, int32(4), conflictApproveCount.Load())
	assert.Equal(t, int32(0), wrongConflictMsgCount.Load(), "losing concurrent approves must report already-processed, not subdomain-taken")

	// Verify agent created, wallet = 200,000 (initial) + 500,000 (initial fund) = 700,000, and reconciliation diff == 0!
	createdAgent, err := model.GetAgentByUserID(f.directUserA.Id)
	require.NoError(t, err)
	assert.Equal(t, "pixel-final", createdAgent.SubdomainPrefix)
	assert.Equal(t, "0.750000", string(createdAgent.DefaultWholesaleRatio))
	assert.Equal(t, int64(200_000), createdAgent.InitialWalletQuota)

	updatedUser, err := model.GetUserById(f.directUserA.Id, false)
	require.NoError(t, err)
	assert.Equal(t, 700_000, updatedUser.Quota)

	report, err := service.ReconcileAgent(createdAgent.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(700_000), report.PlatformNetFunded)
	assert.Equal(t, int64(700_000), report.AgentWalletQuota)
	assert.Equal(t, int64(0), report.Diff)
	assert.True(t, report.Balanced)

	// Verify subdomain immediately resolves to DomainKindAgent (cache invalidated).
	domainCtx := service.ResolveAgentHost("pixel-final.28.al")
	assert.Equal(t, service.DomainKindAgent, domainCtx.Kind)
	assert.Equal(t, createdAgent.ID, domainCtx.AgentID)

	// Verify audit log recorded agent_application.approve.
	var approveAuditCount int64
	require.NoError(t, f.db.Model(&model.AgentAuditLog{}).
		Where("action = ? AND agent_id = ?", "agent_application.approve", createdAgent.ID).
		Count(&approveAuditCount).Error)
	assert.Equal(t, int64(1), approveAuditCount)
}

func TestAgentApplicationReviewFixesRegressions(t *testing.T) {
	f := setupAgentApplicationFixture(t)

	// 1. P1-4: Pending async Task & Midjourney block eligibility; terminal task does not.
	pendingTask := &model.Task{
		TaskID: "task-pending-1",
		UserId: f.directUserA.Id,
		Status: model.TaskStatusInProgress,
	}
	require.NoError(t, f.db.Create(pendingTask).Error)
	elig, err := model.CheckAgentApplicationEligibility(f.directUserA.Id)
	require.NoError(t, err)
	assert.False(t, elig.Eligible)
	assert.Equal(t, "PENDING_ASYNC_TASK", elig.ReasonCode)

	// Mark task finished -> user becomes eligible again.
	require.NoError(t, f.db.Model(&model.Task{}).Where("id = ?", pendingTask.ID).Update("status", model.TaskStatusSuccess).Error)
	elig, err = model.CheckAgentApplicationEligibility(f.directUserA.Id)
	require.NoError(t, err)
	assert.True(t, elig.Eligible)

	// Pending Midjourney task also blocks eligibility.
	pendingMj := &model.Midjourney{
		UserId: f.directUserA.Id,
		MjId:   "mj-pending-1",
		Status: "IN_PROGRESS",
	}
	require.NoError(t, f.db.Create(pendingMj).Error)
	elig, err = model.CheckAgentApplicationEligibility(f.directUserA.Id)
	require.NoError(t, err)
	assert.False(t, elig.Eligible)
	assert.Equal(t, "PENDING_ASYNC_TASK", elig.ReasonCode)
	require.NoError(t, f.db.Delete(pendingMj).Error)

	// 2. Submit clean application for directUserA.
	appA, err := model.SubmitAgentApplicationTx(model.SubmitAgentApplicationParams{
		UserID:        f.directUserA.Id,
		DesiredName:   "Studio Nova",
		DesiredPrefix: "studionova",
		ContactInfo:   "tg:@nova",
	})
	require.NoError(t, err)

	// 3. P1-3: Validation rejects ratio "0", "0.0000001", default_sub_user_group outside allowed_groups, and oversized logo_url with HTTP 400.
	badCases := []struct {
		name    string
		payload map[string]any
	}{
		{
			name: "zero wholesale ratio",
			payload: map[string]any{
				"name":                    "Studio Nova",
				"subdomain_prefix":        "studionova",
				"default_wholesale_ratio": "0",
			},
		},
		{
			name: "sub-micro wholesale ratio",
			payload: map[string]any{
				"name":                    "Studio Nova",
				"subdomain_prefix":        "studionova",
				"default_wholesale_ratio": "0.0000001",
			},
		},
		{
			name: "default group not in allowed groups",
			payload: map[string]any{
				"name":                    "Studio Nova",
				"subdomain_prefix":        "studionova",
				"default_wholesale_ratio": "0.8",
				"allowed_groups":          []string{"vip"},
				"default_sub_user_group":  "default",
			},
		},
		{
			name: "oversized logo url",
			payload: map[string]any{
				"name":                    "Studio Nova",
				"subdomain_prefix":        "studionova",
				"default_wholesale_ratio": "0.8",
				"logo_url":                "https://cdn.28.al/" + string(bytes.Repeat([]byte("a"), 510)),
			},
		},
	}
	for _, tc := range badCases {
		rec := performAppJSON(newAgentApplicationTestEngine(f.rootUser), http.MethodPost, fmt.Sprintf("/api/admin/agent-applications/%d/approve", appA.ID), "new.28.al", tc.payload)
		assert.Equal(t, http.StatusBadRequest, rec.Code, tc.name)
	}

	// 4. P1-1 + P1-4: If applicant acquires an active subscription between submit and approve,
	// approval returns HTTP 400 ErrAgentUserHasActiveSubscription and is NOT rewritten to 409
	// ErrAgentSubdomainTaken even when the requested prefix ("alice") already exists!
	now := common.GetTimestamp()
	subAfterSubmit := &model.UserSubscription{
		UserId:    f.directUserA.Id,
		PlanId:    1,
		Status:    "active",
		StartTime: now - 10,
		EndTime:   now + 3600,
	}
	require.NoError(t, f.db.Create(subAfterSubmit).Error)
	recSubBlock := performAppJSON(newAgentApplicationTestEngine(f.rootUser), http.MethodPost, fmt.Sprintf("/api/admin/agent-applications/%d/approve", appA.ID), "new.28.al", map[string]any{
		"name":                    "Studio Nova",
		"subdomain_prefix":        "alice", // collides with existing agentA!
		"default_wholesale_ratio": "0.8",
	})
	assert.Equal(t, http.StatusBadRequest, recSubBlock.Code)
	assert.Contains(t, recSubBlock.Body.String(), "active platform subscription")
	require.NoError(t, f.db.Delete(subAfterSubmit).Error)

	// Same check when pending async Task appears between submit and approve.
	taskAfterSubmit := &model.Task{
		TaskID: "task-after-submit",
		UserId: f.directUserA.Id,
		Status: model.TaskStatusQueued,
	}
	require.NoError(t, f.db.Create(taskAfterSubmit).Error)
	recTaskBlock := performAppJSON(newAgentApplicationTestEngine(f.rootUser), http.MethodPost, fmt.Sprintf("/api/admin/agent-applications/%d/approve", appA.ID), "new.28.al", map[string]any{
		"name":                    "Studio Nova",
		"subdomain_prefix":        "studionova",
		"default_wholesale_ratio": "0.8",
	})
	assert.Equal(t, http.StatusBadRequest, recTaskBlock.Code)
	assert.Contains(t, recTaskBlock.Body.String(), "in-progress async tasks")
	require.NoError(t, f.db.Delete(taskAfterSubmit).Error)

	// 5. P2-2: Case-insensitive keyword search finds "Studio Nova" with uppercase query.
	searchRec := performAppJSON(newAgentApplicationTestEngine(f.adminUser), http.MethodGet, "/api/admin/agent-applications?keyword=STUDIO+NOVA", "new.28.al", nil)
	require.Equal(t, http.StatusOK, searchRec.Code)
	assert.Contains(t, searchRec.Body.String(), "Studio Nova")

	// 6. P1-2: Approve application and verify GET /api/agent/application/mine does NOT leak
	// reviewer_username or reviewer_user_id to the applicant, while admin list still includes it.
	okApproveRec := performAppJSON(newAgentApplicationTestEngine(f.rootUser), http.MethodPost, fmt.Sprintf("/api/admin/agent-applications/%d/approve", appA.ID), "new.28.al", map[string]any{
		"name":                    "Studio Nova",
		"subdomain_prefix":        "studionova",
		"default_wholesale_ratio": "0.8",
		"allowed_groups":          []string{"vip"},
		"default_sub_user_group":  "vip",
		"review_remark":           "Approved",
	})
	require.Equal(t, http.StatusOK, okApproveRec.Code)

	mineRec := performAppJSON(newAgentApplicationTestEngine(f.directUserA), http.MethodGet, "/api/agent/application/mine", "new.28.al", nil)
	require.Equal(t, http.StatusOK, mineRec.Code)
	assert.NotContains(t, mineRec.Body.String(), "reviewer_username")
	assert.NotContains(t, mineRec.Body.String(), "reviewer_user_id")
	assert.NotContains(t, mineRec.Body.String(), f.rootUser.Username)

	adminAfterRec := performAppJSON(newAgentApplicationTestEngine(f.adminUser), http.MethodGet, "/api/admin/agent-applications?status=approved", "new.28.al", nil)
	require.Equal(t, http.StatusOK, adminAfterRec.Code)
	assert.Contains(t, adminAfterRec.Body.String(), f.rootUser.Username)
}

func TestAgentApplicationApproveAllowSubOnlineTopUpAndCooldown(t *testing.T) {
	f := setupAgentApplicationFixture(t)

	// 1. Approve directUserA with allow_sub_online_topup: false -> DisableSubOnlineTopUp == 1 & recorded in audit log.
	appA, err := model.SubmitAgentApplicationTx(model.SubmitAgentApplicationParams{
		UserID:        f.directUserA.Id,
		DesiredName:   "Offline Only Studio",
		DesiredPrefix: "offlineonly",
		ContactInfo:   "wechat:offline",
	})
	require.NoError(t, err)

	recA := performAppJSON(
		newAgentApplicationTestEngine(f.rootUser),
		http.MethodPost,
		fmt.Sprintf("/api/admin/agent-applications/%d/approve", appA.ID),
		"new.28.al",
		map[string]any{
			"name":                    "Offline Only Studio",
			"subdomain_prefix":        "offlineonly",
			"default_wholesale_ratio": "0.8",
			"allow_sub_online_topup":  false,
		},
	)
	require.Equal(t, http.StatusOK, recA.Code, recA.Body.String())
	assert.Contains(t, recA.Body.String(), `"allow_sub_online_topup":false`)

	agentA, err := model.GetAgentByUserID(f.directUserA.Id)
	require.NoError(t, err)
	assert.Equal(t, 1, agentA.DisableSubOnlineTopUp)
	assert.False(t, agentA.AllowsSubOnlineTopUp())

	var auditA model.AgentAuditLog
	require.NoError(t, f.db.Where("action = ? AND agent_id = ?", "agent_application.approve", agentA.ID).First(&auditA).Error)
	assert.Contains(t, string(auditA.AfterJSON), `"allow_sub_online_topup":false`)

	// 2. Reject directUserB -> ListAdminAgentApplications exposes cooldown_until > reviewed_at.
	appB, err := model.SubmitAgentApplicationTx(model.SubmitAgentApplicationParams{
		UserID:        f.directUserB.Id,
		DesiredName:   "Cooldown Studio",
		DesiredPrefix: "cooldownstudio",
		ContactInfo:   "tg:@cooldown",
	})
	require.NoError(t, err)

	recReject := performAppJSON(
		newAgentApplicationTestEngine(f.rootUser),
		http.MethodPost,
		fmt.Sprintf("/api/admin/agent-applications/%d/reject", appB.ID),
		"new.28.al",
		map[string]any{"review_remark": "Incomplete details"},
	)
	require.Equal(t, http.StatusOK, recReject.Code, recReject.Body.String())

	rows, _, _, err := model.ListAdminAgentApplications(model.AgentApplicationListFilter{Status: model.AgentApplicationStatusRejected}, 0, 20)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Greater(t, rows[0].CooldownUntil, rows[0].ReviewedAt)
}

func TestAgentApplicationFieldsConflictsAvailabilityAnd3LevelApprove(t *testing.T) {
	f := setupAgentApplicationFixture(t)

	// Give agentA a distinct brand name so we can test name vs brand_name independently.
	require.NoError(t, f.db.Model(&model.Agent{}).Where("id = ?", f.agentA.ID).Update("brand_name", "Alice Cloud Brand").Error)

	// Add a third regular user for multi-applicant pending conflict checks.
	pwHash, err := common.HashAccountPassword("StrongPass123!")
	require.NoError(t, err)
	directUserC := &model.User{
		Username:    "direct_c",
		Password:    pwHash,
		Email:       "direct_c@example.com",
		DisplayName: "direct_c",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Quota:       100_000,
		Group:       "default",
		AffCode:     common.GetRandomString(6),
		AuthVersion: 1,
	}
	require.NoError(t, f.db.Create(directUserC).Error)

	// 1. desired_logo_url validation: reject http://, SSRF hosts, and >512 chars on submit.
	for _, tc := range []struct {
		name string
		url  string
	}{
		{"http scheme", "http://cdn.example.com/logo.png"},
		{"loopback IP", "https://127.0.0.1/logo.png"},
		{"internal host", "https://assets.internal/logo.png"},
		{"oversized url", "https://cdn.example.com/" + string(bytes.Repeat([]byte("x"), 500))},
	} {
		rec := performAppJSON(newAgentApplicationTestEngine(f.directUserA), http.MethodPost, "/api/agent/application", "new.28.al", map[string]any{
			"desired_name":       "Valid Name",
			"desired_brand_name": "Valid Brand",
			"desired_prefix":     "validlogo",
			"desired_logo_url":   tc.url,
			"contact_info":       "tg:@valid",
		})
		assert.Equal(t, http.StatusBadRequest, rec.Code, tc.name)
	}

	// 2. Existing-agent conflicts (case-insensitive & trimmed) return 409 with exact code & field.
	for _, tc := range []struct {
		name      string
		payload   map[string]any
		wantCode  string
		wantField string
	}{
		{
			name: "prefix conflict with existing agent",
			payload: map[string]any{
				"desired_name":   "Fresh Name",
				"desired_prefix": "  ALICE ",
				"contact_info":   "tg:@a",
			},
			wantCode:  "AGENT_SUBDOMAIN_TAKEN",
			wantField: "desired_prefix",
		},
		{
			name: "name conflict with existing agent (case-insensitive)",
			payload: map[string]any{
				"desired_name":       "  existing AGENT ",
				"desired_brand_name": "Unique Brand",
				"desired_prefix":     "freshprefix",
				"contact_info":       "tg:@a",
			},
			wantCode:  "AGENT_NAME_TAKEN",
			wantField: "desired_name",
		},
		{
			name: "explicit brand_name conflict with existing agent",
			payload: map[string]any{
				"desired_name":       "Fresh Name",
				"desired_brand_name": "  alice cloud BRAND ",
				"desired_prefix":     "freshprefix",
				"contact_info":       "tg:@a",
			},
			wantCode:  "AGENT_BRAND_NAME_TAKEN",
			wantField: "desired_brand_name",
		},
		{
			name: "empty brand_name falls back to desired_name and catches existing agent brand",
			payload: map[string]any{
				"desired_name":   "alice cloud brand",
				"desired_prefix": "freshprefix",
				"contact_info":   "tg:@a",
			},
			wantCode:  "AGENT_BRAND_NAME_TAKEN",
			wantField: "desired_brand_name",
		},
	} {
		rec := performAppJSON(newAgentApplicationTestEngine(f.directUserA), http.MethodPost, "/api/agent/application", "new.28.al", tc.payload)
		require.Equal(t, http.StatusConflict, rec.Code, tc.name+": "+rec.Body.String())
		assert.Contains(t, rec.Body.String(), fmt.Sprintf(`"code":"%s"`, tc.wantCode), tc.name)
		assert.Contains(t, rec.Body.String(), fmt.Sprintf(`"field":"%s"`, tc.wantField), tc.name)
	}

	// 3. Submit valid application for directUserA with desired_brand_name + desired_logo_url.
	// Same app having desired_name == desired_brand_name is allowed!
	recSameNameBrand := performAppJSON(newAgentApplicationTestEngine(f.directUserA), http.MethodPost, "/api/agent/application", "new.28.al", map[string]any{
		"desired_name":       "Nebula AI",
		"desired_brand_name": "Nebula AI",
		"desired_prefix":     "nebula",
		"desired_logo_url":   "https://cdn.example.com/nebula.png",
		"contact_info":       "tg:@nebula",
		"apply_reason":       "AI platform",
	})
	require.Equal(t, http.StatusOK, recSameNameBrand.Code, recSameNameBrand.Body.String())
	var appAResp struct {
		Success bool                   `json:"success"`
		Data    model.AgentApplication `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recSameNameBrand.Body.Bytes(), &appAResp))
	assert.Equal(t, "Nebula AI", appAResp.Data.DesiredBrandName)
	assert.Equal(t, "https://cdn.example.com/nebula.png", appAResp.Data.DesiredLogoURL)

	// 4. Pending application conflicts block directUserB across prefix, name, and effective brand.
	for _, tc := range []struct {
		name      string
		payload   map[string]any
		wantCode  string
		wantField string
	}{
		{
			name: "pending prefix conflict",
			payload: map[string]any{
				"desired_name":   "Other Name",
				"desired_prefix": "NEBULA",
				"contact_info":   "tg:@b",
			},
			wantCode:  "AGENT_PREFIX_PENDING_CONFLICT",
			wantField: "desired_prefix",
		},
		{
			name: "pending name conflict",
			payload: map[string]any{
				"desired_name":       "  nebula ai ",
				"desired_brand_name": "Different Brand",
				"desired_prefix":     "otherprefix",
				"contact_info":       "tg:@b",
			},
			wantCode:  "AGENT_NAME_PENDING_CONFLICT",
			wantField: "desired_name",
		},
		{
			name: "pending brand conflict",
			payload: map[string]any{
				"desired_name":       "Other Name",
				"desired_brand_name": "NEBULA AI",
				"desired_prefix":     "otherprefix",
				"contact_info":       "tg:@b",
			},
			wantCode:  "AGENT_BRAND_NAME_PENDING_CONFLICT",
			wantField: "desired_brand_name",
		},
	} {
		rec := performAppJSON(newAgentApplicationTestEngine(f.directUserB), http.MethodPost, "/api/agent/application", "new.28.al", tc.payload)
		require.Equal(t, http.StatusConflict, rec.Code, tc.name+": "+rec.Body.String())
		assert.Contains(t, rec.Body.String(), fmt.Sprintf(`"code":"%s"`, tc.wantCode), tc.name)
		assert.Contains(t, rec.Body.String(), fmt.Sprintf(`"field":"%s"`, tc.wantField), tc.name)
	}

	// 5. Real-time availability endpoint covers all reason enums, privacy, and guards.
	availRec := performAppJSON(
		newAgentApplicationTestEngine(f.directUserB),
		http.MethodGet,
		"/api/agent/application/check-availability?prefix=alice&name=Nebula+AI&brand_name=Alice+Cloud+Brand",
		"new.28.al",
		nil,
	)
	require.Equal(t, http.StatusOK, availRec.Code, availRec.Body.String())
	var availResp struct {
		Success bool                               `json:"success"`
		Data    model.AgentApplicationAvailability `json:"data"`
	}
	require.NoError(t, common.Unmarshal(availRec.Body.Bytes(), &availResp))
	require.True(t, availResp.Success)
	require.NotNil(t, availResp.Data.Prefix)
	assert.False(t, availResp.Data.Prefix.Available)
	assert.Equal(t, model.AvailabilityReasonTakenByAgent, availResp.Data.Prefix.Reason)
	require.NotNil(t, availResp.Data.Name)
	assert.False(t, availResp.Data.Name.Available)
	assert.Equal(t, model.AvailabilityReasonTakenByPending, availResp.Data.Name.Reason)
	require.NotNil(t, availResp.Data.BrandName)
	assert.False(t, availResp.Data.BrandName.Available)
	assert.Equal(t, model.AvailabilityReasonTakenByAgent, availResp.Data.BrandName.Reason)
	// Privacy: response never leaks owner username or applicant info.
	assert.NotContains(t, availRec.Body.String(), f.agentAUser.Username)
	assert.NotContains(t, availRec.Body.String(), f.directUserA.Username)

	// Reserved + invalid + available reasons.
	availReservedRec := performAppJSON(
		newAgentApplicationTestEngine(f.directUserB),
		http.MethodGet,
		"/api/agent/application/check-availability?prefix=admin&name=Free+Studio&brand_name=Free+Brand",
		"new.28.al",
		nil,
	)
	require.Equal(t, http.StatusOK, availReservedRec.Code)
	require.NoError(t, common.Unmarshal(availReservedRec.Body.Bytes(), &availResp))
	assert.Equal(t, model.AvailabilityReasonReserved, availResp.Data.Prefix.Reason)
	assert.True(t, availResp.Data.Name.Available)
	assert.Equal(t, model.AvailabilityReasonAvailable, availResp.Data.Name.Reason)
	assert.True(t, availResp.Data.BrandName.Available)

	availInvalidRec := performAppJSON(
		newAgentApplicationTestEngine(f.directUserB),
		http.MethodGet,
		"/api/agent/application/check-availability?prefix=12345",
		"new.28.al",
		nil,
	)
	require.Equal(t, http.StatusOK, availInvalidRec.Code)
	availResp = struct {
		Success bool                               `json:"success"`
		Data    model.AgentApplicationAvailability `json:"data"`
	}{}
	require.NoError(t, common.Unmarshal(availInvalidRec.Body.Bytes(), &availResp))
	assert.Equal(t, model.AvailabilityReasonInvalid, availResp.Data.Prefix.Reason)
	assert.Nil(t, availResp.Data.Name)
	assert.Nil(t, availResp.Data.BrandName)

	// Guard checks on check-availability: agent subdomain (403), non-regular user (403), disabled (403).
	assert.Equal(t, http.StatusForbidden, performAppJSON(newAgentApplicationTestEngine(f.directUserB), http.MethodGet, "/api/agent/application/check-availability?prefix=free", "alice.28.al", nil).Code)
	assert.Equal(t, http.StatusForbidden, performAppJSON(newAgentApplicationTestEngine(f.agentAUser), http.MethodGet, "/api/agent/application/check-availability?prefix=free", "new.28.al", nil).Code)
	assert.Equal(t, http.StatusForbidden, performAppJSON(newAgentApplicationTestEngine(f.subAUser), http.MethodGet, "/api/agent/application/check-availability?prefix=free", "new.28.al", nil).Code)
	assert.Equal(t, http.StatusForbidden, performAppJSON(newAgentApplicationTestEngine(f.adminUser), http.MethodGet, "/api/agent/application/check-availability?prefix=free", "new.28.al", nil).Code)

	// Rate limit guard: 31st request for same user within 60s returns 429.
	rlEngine := gin.New()
	rlEngine.Use(middleware.AgentDomainResolver())
	rlEngine.Use(func(c *gin.Context) {
		c.Set("id", directUserC.Id)
		c.Set("username", directUserC.Username)
		c.Set("role", directUserC.Role)
		c.Next()
	})
	rlEngine.GET("/api/agent/application/check-availability", middleware.AgentApplicationCheckRateLimit(), AgentCheckApplicationAvailability)
	for i := range 30 {
		r := performAppJSON(rlEngine, http.MethodGet, "/api/agent/application/check-availability?prefix=rlcheck", "new.28.al", nil)
		require.Equal(t, http.StatusOK, r.Code, "request %d should succeed", i+1)
	}
	r31 := performAppJSON(rlEngine, http.MethodGet, "/api/agent/application/check-availability?prefix=rlcheck", "new.28.al", nil)
	assert.Equal(t, http.StatusTooManyRequests, r31.Code)

	// 6. Withdrawing directUserA's application immediately releases prefix/name/brand for directUserB!
	withdrawRec := performAppJSON(newAgentApplicationTestEngine(f.directUserA), http.MethodPost, fmt.Sprintf("/api/agent/application/%d/withdraw", appAResp.Data.ID), "new.28.al", nil)
	require.Equal(t, http.StatusOK, withdrawRec.Code)

	recBClaim := performAppJSON(newAgentApplicationTestEngine(f.directUserB), http.MethodPost, "/api/agent/application", "new.28.al", map[string]any{
		"desired_name":       "Nebula AI",
		"desired_brand_name": "Nebula Cloud",
		"desired_prefix":     "nebula",
		"desired_logo_url":   "https://cdn.example.com/nebula-b.png",
		"contact_info":       "tg:@nebula_b",
	})
	require.Equal(t, http.StatusOK, recBClaim.Code, recBClaim.Body.String())
	var appBResp struct {
		Success bool                   `json:"success"`
		Data    model.AgentApplication `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recBClaim.Body.Bytes(), &appBResp))

	// Rejecting releases prefix/name/brand too!
	rejectB := performAppJSON(newAgentApplicationTestEngine(f.rootUser), http.MethodPost, fmt.Sprintf("/api/admin/agent-applications/%d/reject", appBResp.Data.ID), "new.28.al", map[string]any{
		"review_remark": "Try again later",
	})
	require.Equal(t, http.StatusOK, rejectB.Code)

	recCClaim := performAppJSON(newAgentApplicationTestEngine(directUserC), http.MethodPost, "/api/agent/application", "new.28.al", map[string]any{
		"desired_name":       "Nebula AI",
		"desired_brand_name": "Nebula Cloud",
		"desired_prefix":     "nebula",
		"desired_logo_url":   "https://cdn.example.com/nebula-c.png",
		"contact_info":       "tg:@nebula_c",
	})
	require.Equal(t, http.StatusOK, recCClaim.Code, recCClaim.Body.String())
	var appCResp struct {
		Success bool                   `json:"success"`
		Data    model.AgentApplication `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recCClaim.Body.Bytes(), &appCResp))

	// 7. Keyword search matches desired_brand_name AND admin list detects batched conflicts
	// when an agent later claims the same prefix/name/brand.
	searchBrandRec := performAppJSON(newAgentApplicationTestEngine(f.adminUser), http.MethodGet, "/api/admin/agent-applications?status=pending&keyword=NEBULA+CLOUD", "new.28.al", nil)
	require.Equal(t, http.StatusOK, searchBrandRec.Code)
	assert.Contains(t, searchBrandRec.Body.String(), "Nebula Cloud")

	// Simulate an existing agent later claiming the same name and brand (or prefix) as appC.
	conflictAgent, _, err := model.CreateAgentTx(model.CreateAgentParams{
		Username:              "late_conflict_agent",
		Password:              "StrongPass123!",
		Email:                 "late@28.al",
		Name:                  "Nebula AI",
		BrandName:             "Nebula Cloud",
		SubdomainPrefix:       "nebula",
		DefaultWholesaleRatio: decimal.RequireFromString("0.9"),
		OperatorUserID:        f.rootUser.Id,
		OperatorRole:          "root",
	})
	require.NoError(t, err)
	require.NotNil(t, conflictAgent)

	listConflictRec := performAppJSON(newAgentApplicationTestEngine(f.adminUser), http.MethodGet, "/api/admin/agent-applications?status=pending", "new.28.al", nil)
	require.Equal(t, http.StatusOK, listConflictRec.Code)
	var listConflictResp struct {
		Success bool `json:"success"`
		Data    struct {
			Items []model.AgentApplicationRow `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(listConflictRec.Body.Bytes(), &listConflictResp))
	require.Len(t, listConflictResp.Data.Items, 1)
	require.NotNil(t, listConflictResp.Data.Items[0].Conflicts)
	assert.True(t, listConflictResp.Data.Items[0].Conflicts.Prefix)
	assert.True(t, listConflictResp.Data.Items[0].Conflicts.Name)
	assert.True(t, listConflictResp.Data.Items[0].Conflicts.BrandName)

	// 8. Approve bounds validation & 3-level parity + logo_url fallback/override + name/brand conflict enforcement.
	// Exceeding max_sub_agents (101) fails with 400.
	badMaxSubRec := performAppJSON(newAgentApplicationTestEngine(f.rootUser), http.MethodPost, fmt.Sprintf("/api/admin/agent-applications/%d/approve", appCResp.Data.ID), "new.28.al", map[string]any{
		"name":                   "Nebula Two",
		"brand_name":             "Nebula Two Brand",
		"subdomain_prefix":       "nebula2",
		"allow_create_sub_agent": 1,
		"max_sub_agents":         101,
	})
	assert.Equal(t, http.StatusBadRequest, badMaxSubRec.Code)

	// Name conflict on approve returns 409 with field: "name".
	nameConflictApprove := performAppJSON(newAgentApplicationTestEngine(f.rootUser), http.MethodPost, fmt.Sprintf("/api/admin/agent-applications/%d/approve", appCResp.Data.ID), "new.28.al", map[string]any{
		"name":             "Nebula AI",
		"brand_name":       "Nebula Two Brand",
		"subdomain_prefix": "nebula2",
	})
	require.Equal(t, http.StatusConflict, nameConflictApprove.Code)
	assert.Contains(t, nameConflictApprove.Body.String(), `"field":"name"`)

	// Approve omitting logo_url -> inherits desired_logo_url; allow_self_online_topup=false & allow_create_sub_agent=1 default max_sub_agents=10!
	okApproveC := performAppJSON(newAgentApplicationTestEngine(f.rootUser), http.MethodPost, fmt.Sprintf("/api/admin/agent-applications/%d/approve", appCResp.Data.ID), "new.28.al", map[string]any{
		"name":                    "Nebula Two",
		"brand_name":              "Nebula Two Brand",
		"subdomain_prefix":        "nebula2",
		"allow_self_online_topup": false,
		"allow_create_sub_agent":  1,
	})
	require.Equal(t, http.StatusOK, okApproveC.Code, okApproveC.Body.String())
	approvedAgentC, err := model.GetAgentByUserID(directUserC.Id)
	require.NoError(t, err)
	assert.Equal(t, "https://cdn.example.com/nebula-c.png", approvedAgentC.LogoURL)
	assert.Equal(t, "Nebula Two Brand", approvedAgentC.BrandName)
	assert.Equal(t, 1, approvedAgentC.DisableSelfOnlineTopUp)
	assert.False(t, approvedAgentC.AllowsSelfOnlineTopUp())
	assert.Equal(t, 1, approvedAgentC.AllowCreateSubAgent)
	assert.Equal(t, 10, approvedAgentC.MaxSubAgents)

	// Explicit empty logo_url clears desired_logo_url on approve (tested via directUserA's fresh application).
	appClear, err := model.SubmitAgentApplicationTx(model.SubmitAgentApplicationParams{
		UserID:           f.directUserA.Id,
		DesiredName:      "Clear Logo Studio",
		DesiredBrandName: "Clear Brand",
		DesiredPrefix:    "clearlogo",
		DesiredLogoURL:   "https://cdn.example.com/original.png",
		ContactInfo:      "tg:@clear",
	})
	require.NoError(t, err)
	approveClearRec := performAppJSON(newAgentApplicationTestEngine(f.rootUser), http.MethodPost, fmt.Sprintf("/api/admin/agent-applications/%d/approve", appClear.ID), "new.28.al", map[string]any{
		"name":                   "Clear Logo Studio",
		"subdomain_prefix":       "clearlogo",
		"logo_url":               "",
		"allow_create_sub_agent": 1,
		"max_sub_agents":         25,
	})
	require.Equal(t, http.StatusOK, approveClearRec.Code, approveClearRec.Body.String())
	clearedAgent, err := model.GetAgentByUserID(f.directUserA.Id)
	require.NoError(t, err)
	assert.Equal(t, "", clearedAgent.LogoURL)
	assert.Equal(t, "Clear Brand", clearedAgent.BrandName, "omitted brand_name falls back to desired_brand_name")
	assert.True(t, clearedAgent.AllowsSelfOnlineTopUp(), "allow_self_online_topup defaults to true")
	assert.Equal(t, 1, clearedAgent.AllowCreateSubAgent)
	assert.Equal(t, 25, clearedAgent.MaxSubAgents)

	// 9. AdminUpdateAgent / AgentUpdateSiteConfig / AgentCreateSubAgent / AgentUpdateSubAgent conflict & unchanged-value rules:
	// Updating unrelated field (remark) or same name/brand (different case) does NOT self-conflict.
	sameUpdateRec := performAppJSON(newAgentApplicationTestEngine(f.rootUser), http.MethodPut, fmt.Sprintf("/api/admin/agents/%d", clearedAgent.ID), "new.28.al", map[string]any{
		"name":       "clear logo studio",
		"brand_name": "CLEAR BRAND",
		"remark":     "Updated note",
	})
	require.Equal(t, http.StatusOK, sameUpdateRec.Code, sameUpdateRec.Body.String())

	// Changing name to another agent's name fails with 409 field: "name".
	dupUpdateRec := performAppJSON(newAgentApplicationTestEngine(f.rootUser), http.MethodPut, fmt.Sprintf("/api/admin/agents/%d", clearedAgent.ID), "new.28.al", map[string]any{
		"name": "Nebula Two",
	})
	require.Equal(t, http.StatusConflict, dupUpdateRec.Code)
	assert.Contains(t, dupUpdateRec.Body.String(), `"field":"name"`)

	// Changing brand_name via PUT /api/agent/site-config to another agent's brand fails with 409 field: "brand_name".
	siteDupRec := performAppJSON(newAgentApplicationTestEngine(f.directUserA), http.MethodPut, "/api/agent/site-config", "new.28.al", map[string]any{
		"brand_name": "Nebula Two Brand",
	})
	require.Equal(t, http.StatusConflict, siteDupRec.Code, siteDupRec.Body.String())
	assert.Contains(t, siteDupRec.Body.String(), `"field":"brand_name"`)

	// Sub-agent create rejects duplicate name/brand with 409.
	subCreateDup := performAppJSON(newAgentApplicationTestEngine(f.directUserA), http.MethodPost, "/api/agent/sub-agents", "new.28.al", map[string]any{
		"username":         "sub_dup_1",
		"password":         "StrongPass123!",
		"name":             "Nebula Two",
		"subdomain_prefix": "subdup1",
	})
	require.Equal(t, http.StatusConflict, subCreateDup.Code, subCreateDup.Body.String())
	assert.Contains(t, subCreateDup.Body.String(), `"field":"name"`)

	// Sub-agent create with valid unique values succeeds, then sub-agent update rejects duplicate brand.
	subCreateOK := performAppJSON(newAgentApplicationTestEngine(f.directUserA), http.MethodPost, "/api/agent/sub-agents", "new.28.al", map[string]any{
		"username":         "sub_ok_1",
		"password":         "StrongPass123!",
		"name":             "Sub OK One",
		"brand_name":       "Sub OK Brand",
		"subdomain_prefix": "subok1",
	})
	require.Equal(t, http.StatusOK, subCreateOK.Code, subCreateOK.Body.String())
	subAgent, err := model.GetAgentByPrefix("subok1")
	require.NoError(t, err)

	subUpdateDupBrand := performAppJSON(newAgentApplicationTestEngine(f.directUserA), http.MethodPut, fmt.Sprintf("/api/agent/sub-agents/%d", subAgent.ID), "new.28.al", map[string]any{
		"brand_name": "Nebula Two Brand",
	})
	require.Equal(t, http.StatusConflict, subUpdateDupBrand.Code, subUpdateDupBrand.Body.String())
	assert.Contains(t, subUpdateDupBrand.Body.String(), `"field":"brand_name"`)
}

func TestAgentApplicationReviewHardeningAndConcurrency(t *testing.T) {
	f := setupAgentApplicationFixture(t)

	// P1-1(a): Clearing brand_name to "" when fallback name collides with another agent's brand_name -> 409!
	agentAlpha, _, err := model.CreateAgentTx(model.CreateAgentParams{
		Username:              "alpha_owner",
		Password:              "StrongPass123!",
		Email:                 "alpha@28.al",
		Name:                  "Alpha Core",
		BrandName:             "Alpha Unique Brand",
		SubdomainPrefix:       "alphacore",
		DefaultWholesaleRatio: decimal.RequireFromString("0.9"),
		OperatorUserID:        f.rootUser.Id,
		OperatorRole:          "root",
	})
	require.NoError(t, err)
	agentOther, _, err := model.CreateAgentTx(model.CreateAgentParams{
		Username:              "other_owner",
		Password:              "StrongPass123!",
		Email:                 "other@28.al",
		Name:                  "Other Studio",
		BrandName:             "Alpha Core", // matches agentAlpha.Name!
		SubdomainPrefix:       "otherstudio",
		DefaultWholesaleRatio: decimal.RequireFromString("0.9"),
		OperatorUserID:        f.rootUser.Id,
		OperatorRole:          "root",
	})
	require.NoError(t, err)
	require.NotNil(t, agentOther)

	clearBrandRec := performAppJSON(newAgentApplicationTestEngine(f.rootUser), http.MethodPut, fmt.Sprintf("/api/admin/agents/%d", agentAlpha.ID), "new.28.al", map[string]any{
		"brand_name": "",
	})
	require.Equal(t, http.StatusConflict, clearBrandRec.Code, clearBrandRec.Body.String())
	assert.Contains(t, clearBrandRec.Body.String(), `"field":"brand_name"`)

	// P1-1(b): Agent with brand_name == "" renaming name to collide with another agent's brand_name -> 409!
	require.NoError(t, f.db.Model(&model.Agent{}).Where("id = ?", f.agentA.ID).Update("brand_name", "").Error)
	renameToBrandRec := performAppJSON(newAgentApplicationTestEngine(f.rootUser), http.MethodPut, fmt.Sprintf("/api/admin/agents/%d", f.agentA.ID), "new.28.al", map[string]any{
		"name": "Alpha Unique Brand",
	})
	require.Equal(t, http.StatusConflict, renameToBrandRec.Code, renameToBrandRec.Body.String())
	assert.Contains(t, renameToBrandRec.Body.String(), `"field":"brand_name"`)

	// P1-1(c): Agent A (name="Existing Agent", brand_name="") vs applicant (desired_name="Beta", desired_brand_name="Existing Agent") -> 409!
	crossBrandAppRec := performAppJSON(newAgentApplicationTestEngine(f.directUserA), http.MethodPost, "/api/agent/application", "new.28.al", map[string]any{
		"desired_name":       "Beta Unique",
		"desired_brand_name": "Existing Agent",
		"desired_prefix":     "betaunique",
		"contact_info":       "tg:@beta",
	})
	require.Equal(t, http.StatusConflict, crossBrandAppRec.Code, crossBrandAppRec.Body.String())
	assert.Contains(t, crossBrandAppRec.Body.String(), `"field":"desired_brand_name"`)

	// P2-2: Eligibility thresholds gate check-availability with 403.
	prevCfg := agent_setting.GetConfig()
	agent_setting.SetConfig(agent_setting.Config{
		Enabled:          true,
		RootDomain:       "28.al",
		PrimaryDomain:    "new.28.al",
		SelfApplyEnabled: true,
		ApplyMinQuota:    500_000,
	})
	threshRec := performAppJSON(newAgentApplicationTestEngine(f.directUserA), http.MethodGet, "/api/agent/application/check-availability?prefix=freeprobe", "new.28.al", nil)
	assert.Equal(t, http.StatusForbidden, threshRec.Code)
	agent_setting.SetConfig(prevCfg)

	// P2-4: Distinct error message for oversized agent name vs brand name & CreateChildAgentTx rune check.
	long65 := string(bytes.Repeat([]byte("a"), 65))
	longNameRec := performAppJSON(newAgentApplicationTestEngine(f.directUserA), http.MethodPost, "/api/agent/application", "new.28.al", map[string]any{
		"desired_name":   long65,
		"desired_prefix": "longnameok",
		"contact_info":   "tg:@long",
	})
	assert.Equal(t, http.StatusBadRequest, longNameRec.Code)
	assert.Contains(t, longNameRec.Body.String(), "Agent name exceeds the maximum allowed length")

	_, _, _, childErr := model.CreateChildAgentTx(model.CreateChildAgentParams{
		ParentAgentID:   agentAlpha.ID,
		Username:        "child_long_name",
		Password:        "StrongPass123!",
		Name:            long65,
		SubdomainPrefix: "childlong",
	})
	require.Error(t, childErr)
	assert.Contains(t, childErr.Error(), "Agent name exceeds the maximum allowed length")

	// P2-5: Omitted logo_url on approve still re-validates inherited desired_logo_url via ValidateAgentHTTPSURL!
	appBadLogo, err := model.SubmitAgentApplicationTx(model.SubmitAgentApplicationParams{
		UserID:        f.directUserA.Id,
		DesiredName:   "Inherited Logo Test",
		DesiredPrefix: "inheritedlogo",
		ContactInfo:   "tg:@logo",
	})
	require.NoError(t, err)
	require.NoError(t, f.db.Model(&model.AgentApplication{}).Where("id = ?", appBadLogo.ID).Update("desired_logo_url", "https://127.0.0.1/ssrf.png").Error)
	approveBadLogoRec := performAppJSON(newAgentApplicationTestEngine(f.rootUser), http.MethodPost, fmt.Sprintf("/api/admin/agent-applications/%d/approve", appBadLogo.ID), "new.28.al", map[string]any{
		"name":             "Inherited Logo Test",
		"subdomain_prefix": "inheritedlogo",
	})
	assert.Equal(t, http.StatusBadRequest, approveBadLogoRec.Code, approveBadLogoRec.Body.String())

	// P1-2: Multi-user concurrent SubmitAgentApplicationTx race on SQLite -> strictly 1 succeeds, 7 conflict!
	pwHash, err := common.HashAccountPassword("StrongPass123!")
	require.NoError(t, err)
	const racers = 8
	racerUsers := make([]*model.User, racers)
	for i := range racers {
		u := &model.User{
			Username:    fmt.Sprintf("racer_app_%d", i),
			Password:    pwHash,
			Email:       fmt.Sprintf("racer_app_%d@example.com", i),
			DisplayName: fmt.Sprintf("racer_%d", i),
			Role:        common.RoleCommonUser,
			Status:      common.UserStatusEnabled,
			Quota:       100_000,
			Group:       "default",
			AffCode:     common.GetRandomString(6),
			AuthVersion: 1,
		}
		require.NoError(t, f.db.Create(u).Error)
		racerUsers[i] = u
	}

	var submitOK atomic.Int32
	var submitConflict atomic.Int32
	var submitOtherErr atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range racers {
		uid := racerUsers[i].Id
		wg.Go(func() {
			<-start
			_, submitErr := model.SubmitAgentApplicationTx(model.SubmitAgentApplicationParams{
				UserID:           uid,
				DesiredName:      "Race Winner Studio",
				DesiredBrandName: "Race Winner Brand",
				DesiredPrefix:    "racewinner",
				ContactInfo:      "tg:@racer",
			})
			switch submitErr {
			case nil:
				submitOK.Add(1)
			case model.ErrAgentPrefixPendingConflict, model.ErrAgentNamePendingConflict, model.ErrAgentBrandNamePendingConflict:
				submitConflict.Add(1)
			default:
				submitOtherErr.Add(1)
			}
		})
	}
	close(start)
	wg.Wait()
	assert.Equal(t, int32(1), submitOK.Load(), "strictly 1 concurrent multi-user application should succeed")
	assert.Equal(t, int32(racers-1), submitConflict.Load(), "all other racers must receive conflict error")
	assert.Equal(t, int32(0), submitOtherErr.Load(), "zero unexpected/deadlock errors allowed")

	// P1-2: Concurrent CreateAgentTx with distinct prefixes/usernames but identical name -> strictly 1 succeeds!
	var createOK atomic.Int32
	var createConflict atomic.Int32
	var createOtherErr atomic.Int32
	start2 := make(chan struct{})
	for i := range racers {
		idx := i
		wg.Go(func() {
			<-start2
			_, _, createErr := model.CreateAgentTx(model.CreateAgentParams{
				Username:              fmt.Sprintf("race_agent_%d", idx),
				Password:              "StrongPass123!",
				Email:                 fmt.Sprintf("race_agent_%d@28.al", idx),
				Name:                  "Concurrent Agent Name",
				BrandName:             fmt.Sprintf("Unique Brand %d", idx),
				SubdomainPrefix:       fmt.Sprintf("raceag%d", idx),
				DefaultWholesaleRatio: decimal.RequireFromString("0.9"),
				OperatorUserID:        f.rootUser.Id,
				OperatorRole:          "root",
			})
			switch createErr {
			case nil:
				createOK.Add(1)
			case model.ErrAgentNameTaken, model.ErrAgentBrandNameTaken:
				createConflict.Add(1)
			default:
				createOtherErr.Add(1)
			}
		})
	}
	close(start2)
	wg.Wait()
	assert.Equal(t, int32(1), createOK.Load(), "strictly 1 concurrent CreateAgentTx with same name should succeed")
	assert.Equal(t, int32(racers-1), createConflict.Load())
	assert.Equal(t, int32(0), createOtherErr.Load())
}

func TestAdminListAgentsPendingCountAndApplicationListOptimization(t *testing.T) {
	f := setupAgentApplicationFixture(t)

	type adminAgentsResp struct {
		Success bool `json:"success"`
		Data    struct {
			Page                     int                 `json:"page"`
			PageSize                 int                 `json:"page_size"`
			Total                    int64               `json:"total"`
			PendingApplicationsCount int64               `json:"pending_applications_count"`
			Items                    []adminAgentSummary `json:"items"`
		} `json:"data"`
	}

	fetchAdminAgents := func(path string) adminAgentsResp {
		rec := performAppJSON(newAgentApplicationTestEngine(f.adminUser), http.MethodGet, path, "new.28.al", nil)
		require.Equal(t, http.StatusOK, rec.Code)
		var resp adminAgentsResp
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp))
		require.True(t, resp.Success)
		return resp
	}

	// 1. Initially 0 pending applications.
	resp0 := fetchAdminAgents("/api/admin/agents?p=1&page_size=20")
	assert.Equal(t, int64(1), resp0.Data.Total)
	assert.Len(t, resp0.Data.Items, 1)
	assert.Equal(t, int64(0), resp0.Data.PendingApplicationsCount)

	// 2. Submit 2 pending applications -> pending_applications_count becomes 2.
	appA, err := model.SubmitAgentApplicationTx(model.SubmitAgentApplicationParams{
		UserID:           f.directUserA.Id,
		DesiredName:      "Alpha Cloud",
		DesiredBrandName: "Alpha Brand",
		DesiredPrefix:    "alphacloud",
		ContactInfo:      "tg:@alpha",
		ApplyReason:      "Enterprise reseller",
	})
	require.NoError(t, err)

	appB, err := model.SubmitAgentApplicationTx(model.SubmitAgentApplicationParams{
		UserID:           f.directUserB.Id,
		DesiredName:      "Beta Cloud",
		DesiredBrandName: "Beta Brand",
		DesiredPrefix:    "betacloud",
		ContactInfo:      "tg:@beta",
		ApplyReason:      "Regional reseller",
	})
	require.NoError(t, err)

	resp2 := fetchAdminAgents("/api/admin/agents?p=1&page_size=20")
	assert.Equal(t, int64(2), resp2.Data.PendingApplicationsCount)

	// Filtering agents list to 0 matches still reports global pending_applications_count = 2.
	respFiltered := fetchAdminAgents("/api/admin/agents?p=1&page_size=20&keyword=doesnotexist")
	assert.Equal(t, int64(0), respFiltered.Data.Total)
	assert.Empty(t, respFiltered.Data.Items)
	assert.Equal(t, int64(2), respFiltered.Data.PendingApplicationsCount)

	// 3. ListAdminAgentApplications parity across status=pending, status="", status="all", and keyword != "".
	pendingRows, pendingTotal, pendingCount, err := model.ListAdminAgentApplications(model.AgentApplicationListFilter{
		Status: model.AgentApplicationStatusPending,
	}, 0, 20)
	require.NoError(t, err)
	assert.Equal(t, int64(2), pendingTotal)
	assert.Equal(t, int64(2), pendingCount)
	require.Len(t, pendingRows, 2)
	assert.Equal(t, "direct_b", pendingRows[0].Username)
	assert.Equal(t, "direct_a", pendingRows[1].Username)
	assert.Equal(t, "direct_a@example.com", pendingRows[1].Email)

	// Keyword search against joined users.username & users.email keeps global pendingCount = 2.
	kwRows, kwTotal, kwPendingCount, err := model.ListAdminAgentApplications(model.AgentApplicationListFilter{
		Status:  model.AgentApplicationStatusPending,
		Keyword: "direct_a@example.com",
	}, 0, 20)
	require.NoError(t, err)
	assert.Equal(t, int64(1), kwTotal)
	assert.Equal(t, int64(2), kwPendingCount)
	require.Len(t, kwRows, 1)
	assert.Equal(t, appA.ID, kwRows[0].ID)

	// 4. Approve appA -> pending_applications_count drops from 2 to 1 and total agents becomes 2.
	approveRec := performAppJSON(
		newAgentApplicationTestEngine(f.rootUser),
		http.MethodPost,
		fmt.Sprintf("/api/admin/agent-applications/%d/approve", appA.ID),
		"new.28.al",
		map[string]any{
			"name":                    "Alpha Cloud",
			"subdomain_prefix":        "alphacloud",
			"brand_name":              "Alpha Brand",
			"default_wholesale_ratio": "0.85",
		},
	)
	require.Equal(t, http.StatusOK, approveRec.Code)

	resp1 := fetchAdminAgents("/api/admin/agents?p=1&page_size=20")
	assert.Equal(t, int64(2), resp1.Data.Total)
	assert.Equal(t, int64(1), resp1.Data.PendingApplicationsCount)

	// Verify ListAdminAgentApplications with status="" and status="all" returns total=2, pendingCount=1.
	for _, statusFilter := range []string{"", "all"} {
		allRows, allTotal, allPending, listErr := model.ListAdminAgentApplications(model.AgentApplicationListFilter{
			Status: statusFilter,
		}, 0, 20)
		require.NoError(t, listErr)
		assert.Equal(t, int64(2), allTotal)
		assert.Equal(t, int64(1), allPending)
		assert.Len(t, allRows, 2)
	}

	// Verify status=pending with keyword="" returns total=1, pendingCount=1.
	pRowsAfterApprove, pTotalAfterApprove, pCountAfterApprove, err := model.ListAdminAgentApplications(model.AgentApplicationListFilter{
		Status: model.AgentApplicationStatusPending,
	}, 0, 20)
	require.NoError(t, err)
	assert.Equal(t, int64(1), pTotalAfterApprove)
	assert.Equal(t, int64(1), pCountAfterApprove)
	require.Len(t, pRowsAfterApprove, 1)
	assert.Equal(t, appB.ID, pRowsAfterApprove[0].ID)

	// 5. Reject appB -> pending_applications_count drops from 1 to 0.
	rejectRec := performAppJSON(
		newAgentApplicationTestEngine(f.rootUser),
		http.MethodPost,
		fmt.Sprintf("/api/admin/agent-applications/%d/reject", appB.ID),
		"new.28.al",
		map[string]any{"review_remark": "Insufficient info"},
	)
	require.Equal(t, http.StatusOK, rejectRec.Code)

	respFinal := fetchAdminAgents("/api/admin/agents?p=1&page_size=20")
	assert.Equal(t, int64(2), respFinal.Data.Total)
	assert.Equal(t, int64(0), respFinal.Data.PendingApplicationsCount)

	// 6. P2-1 graceful degradation: if CountPendingAgentApplications fails, GET /api/admin/agents
	// still returns HTTP 200 with agents items and omits pending_applications_count so frontend fallback triggers.
	require.NoError(t, f.db.Migrator().DropTable(&model.AgentApplication{}))
	degradedRec := performAppJSON(newAgentApplicationTestEngine(f.adminUser), http.MethodGet, "/api/admin/agents?p=1&page_size=20", "new.28.al", nil)
	require.Equal(t, http.StatusOK, degradedRec.Code)
	var degradedRaw struct {
		Success bool           `json:"success"`
		Data    map[string]any `json:"data"`
	}
	require.NoError(t, common.Unmarshal(degradedRec.Body.Bytes(), &degradedRaw))
	require.True(t, degradedRaw.Success)
	assert.Equal(t, float64(2), degradedRaw.Data["total"])
	_, hasPendingKey := degradedRaw.Data["pending_applications_count"]
	assert.False(t, hasPendingKey, "pending_applications_count should be omitted on secondary count error")
}

func TestAgentApplicationPendingOrdersTTLAbandonAndApprovalCleanup(t *testing.T) {
	f := setupAgentApplicationFixture(t)
	now := common.GetTimestamp()

	// 1. Stale pending orders (> 2h epay, > 24h stripe, malformed create_time=0) do NOT block eligibility or submit.
	staleTopUp := &model.TopUp{
		UserId:          f.directUserA.Id,
		Amount:          10,
		TradeNo:         "APP-STALE-EPAY-1",
		PaymentProvider: model.PaymentProviderEpay,
		CreateTime:      now - 7200 - 30,
		Status:          common.TopUpStatusPending,
	}
	staleSub := &model.SubscriptionOrder{
		UserId:          f.directUserA.Id,
		PlanId:          1,
		TradeNo:         "APP-STALE-STRIPE-1",
		PaymentProvider: model.PaymentProviderStripe,
		CreateTime:      now - 86400 - 30,
		Status:          common.TopUpStatusPending,
	}
	malformedTopUp := &model.TopUp{
		UserId:          f.directUserA.Id,
		Amount:          5,
		TradeNo:         "APP-STALE-MALFORMED-1",
		PaymentProvider: model.PaymentProviderStripe,
		CreateTime:      0,
		Status:          common.TopUpStatusPending,
	}
	paidTopUpA := &model.TopUp{
		UserId:          f.directUserA.Id,
		Amount:          20,
		TradeNo:         "APP-PAID-KEEP-A",
		PaymentProvider: model.PaymentProviderEpay,
		CreateTime:      now - 9000,
		Status:          common.TopUpStatusSuccess,
	}
	otherUserPending := &model.TopUp{
		UserId:          f.directUserB.Id,
		Amount:          10,
		TradeNo:         "APP-OTHER-USER-B",
		PaymentProvider: model.PaymentProviderEpay,
		CreateTime:      now - 9000,
		Status:          common.TopUpStatusPending,
	}
	for _, rec := range []any{staleTopUp, staleSub, malformedTopUp, paidTopUpA, otherUserPending} {
		require.NoError(t, f.db.Create(rec).Error)
	}

	eligA, err := model.CheckAgentApplicationEligibility(f.directUserA.Id)
	require.NoError(t, err)
	assert.True(t, eligA.Eligible)
	assert.Zero(t, eligA.PendingTopUpCount)
	assert.Zero(t, eligA.PendingSubscriptionOrderCount)
	assert.Zero(t, eligA.PendingOrdersBlockingUntil)
	assert.False(t, eligA.CanAbandonPendingOrders)

	// Submit application while stale orders exist -> succeeds.
	submitRec := performAppJSON(newAgentApplicationTestEngine(f.directUserA), http.MethodPost, "/api/agent/application", "new.28.al", map[string]any{
		"desired_name":   "Stale Cleanup Studio",
		"desired_prefix": "stalestudio",
		"contact_info":   "tg:@stale",
	})
	require.Equal(t, http.StatusOK, submitRec.Code)
	var submitResp struct {
		Success bool                   `json:"success"`
		Data    model.AgentApplication `json:"data"`
	}
	require.NoError(t, common.Unmarshal(submitRec.Body.Bytes(), &submitResp))
	require.True(t, submitResp.Success)

	// If an active in-window pending order appears before approval, approval is blocked and does NOT expire the active order.
	activeTopUpBeforeApprove := &model.TopUp{
		UserId:          f.directUserA.Id,
		Amount:          10,
		TradeNo:         "APP-ACTIVE-BLOCK-APPROVE",
		PaymentProvider: model.PaymentProviderEpay,
		CreateTime:      now - 60,
		Status:          common.TopUpStatusPending,
	}
	require.NoError(t, f.db.Create(activeTopUpBeforeApprove).Error)
	approveBlockedRec := performAppJSON(
		newAgentApplicationTestEngine(f.rootUser),
		http.MethodPost,
		fmt.Sprintf("/api/admin/agent-applications/%d/approve", submitResp.Data.ID),
		"new.28.al",
		map[string]any{
			"name":                    "Stale Cleanup Studio",
			"subdomain_prefix":        "stalestudio",
			"default_wholesale_ratio": "0.9",
		},
	)
	assert.Equal(t, http.StatusBadRequest, approveBlockedRec.Code)

	var activeCheck model.TopUp
	require.NoError(t, f.db.Where("trade_no = ?", "APP-ACTIVE-BLOCK-APPROVE").First(&activeCheck).Error)
	assert.Equal(t, common.TopUpStatusPending, activeCheck.Status, "active in-window order must not be expired when approval fails")
	require.NoError(t, f.db.Delete(activeTopUpBeforeApprove).Error)

	// Now approve -> succeeds AND atomically expires directUserA's stale pending orders only.
	approveOKRec := performAppJSON(
		newAgentApplicationTestEngine(f.rootUser),
		http.MethodPost,
		fmt.Sprintf("/api/admin/agent-applications/%d/approve", submitResp.Data.ID),
		"new.28.al",
		map[string]any{
			"name":                    "Stale Cleanup Studio",
			"subdomain_prefix":        "stalestudio",
			"default_wholesale_ratio": "0.9",
		},
	)
	require.Equal(t, http.StatusOK, approveOKRec.Code)

	for tradeNo, wantStatus := range map[string]string{
		"APP-STALE-EPAY-1":      common.TopUpStatusExpired,
		"APP-STALE-MALFORMED-1": common.TopUpStatusExpired,
		"APP-PAID-KEEP-A":       common.TopUpStatusSuccess,
		"APP-OTHER-USER-B":      common.TopUpStatusPending,
	} {
		var row model.TopUp
		require.NoError(t, f.db.Where("trade_no = ?", tradeNo).First(&row).Error)
		assert.Equal(t, wantStatus, row.Status, "trade_no=%s", tradeNo)
	}
	var gotStaleSub model.SubscriptionOrder
	require.NoError(t, f.db.Where("trade_no = ?", "APP-STALE-STRIPE-1").First(&gotStaleSub).Error)
	assert.Equal(t, common.TopUpStatusExpired, gotStaleSub.Status)

	// 2. Eligibility enrichment & blocker precedence on directUserB.
	epayCreatedAt := now - 300
	stripeSubCreatedAt := now - 600
	activeTopUpB := &model.TopUp{
		UserId:          f.directUserB.Id,
		Amount:          10,
		TradeNo:         "B-ACTIVE-EPAY-1",
		PaymentProvider: model.PaymentProviderEpay,
		CreateTime:      epayCreatedAt,
		Status:          common.TopUpStatusPending,
	}
	activeSubOrderB := &model.SubscriptionOrder{
		UserId:          f.directUserB.Id,
		PlanId:          1,
		TradeNo:         "B-ACTIVE-STRIPE-SUB-1",
		PaymentProvider: model.PaymentProviderStripe,
		CreateTime:      stripeSubCreatedAt,
		Status:          common.TopUpStatusPending,
	}
	paidTopUpB := &model.TopUp{
		UserId:          f.directUserB.Id,
		Amount:          30,
		TradeNo:         "B-PAID-KEEP-1",
		PaymentProvider: model.PaymentProviderEpay,
		CreateTime:      now - 100,
		Status:          common.TopUpStatusSuccess,
	}
	for _, rec := range []any{activeTopUpB, activeSubOrderB, paidTopUpB} {
		require.NoError(t, f.db.Create(rec).Error)
	}

	// Non-pending blocker (EMAIL_REQUIRED on directUserB who has empty email) takes precedence over pending orders.
	prevCfg := agent_setting.GetConfig()
	agent_setting.SetConfig(agent_setting.Config{
		Enabled:           true,
		RootDomain:        "28.al",
		PrimaryDomain:     "new.28.al",
		SelfApplyEnabled:  true,
		ApplyRequireEmail: true,
	})
	eligBlockedByEmail, err := model.CheckAgentApplicationEligibility(f.directUserB.Id)
	require.NoError(t, err)
	assert.False(t, eligBlockedByEmail.Eligible)
	assert.Equal(t, "EMAIL_REQUIRED", eligBlockedByEmail.ReasonCode)
	assert.False(t, eligBlockedByEmail.CanAbandonPendingOrders)
	agent_setting.SetConfig(prevCfg)

	// Without non-pending blockers, eligibility returns PENDING_TOP_UP with counts across BOTH tables and max BlockingUntil.
	eligBRec := performAppJSON(newAgentApplicationTestEngine(f.directUserB), http.MethodGet, "/api/agent/application/eligibility", "new.28.al", nil)
	require.Equal(t, http.StatusOK, eligBRec.Code)
	var eligBResp struct {
		Success bool                              `json:"success"`
		Data    model.AgentApplicationEligibility `json:"data"`
	}
	require.NoError(t, common.Unmarshal(eligBRec.Body.Bytes(), &eligBResp))
	assert.False(t, eligBResp.Data.Eligible)
	assert.Equal(t, "PENDING_TOP_UP", eligBResp.Data.ReasonCode)
	assert.Equal(t, 1, eligBResp.Data.PendingTopUpCount)
	assert.Equal(t, 1, eligBResp.Data.PendingSubscriptionOrderCount)
	assert.Equal(t, stripeSubCreatedAt+model.AgentPendingOrderMaxTTLSeconds, eligBResp.Data.PendingOrdersBlockingUntil)
	assert.True(t, eligBResp.Data.CanAbandonPendingOrders)

	// 3. POST /api/agent/application/abandon-pending-orders guards & strict payload validation.
	// Agent subdomain -> 403.
	subDomainRec := performAppJSON(newAgentApplicationTestEngine(f.directUserB), http.MethodPost, "/api/agent/application/abandon-pending-orders", "alice.28.al", map[string]any{"confirm_unpaid": true})
	assert.Equal(t, http.StatusForbidden, subDomainRec.Code)

	// Self-apply disabled -> 403.
	agent_setting.SetConfig(agent_setting.Config{
		Enabled:          true,
		RootDomain:       "28.al",
		PrimaryDomain:    "new.28.al",
		SelfApplyEnabled: false,
	})
	disabledRec := performAppJSON(newAgentApplicationTestEngine(f.directUserB), http.MethodPost, "/api/agent/application/abandon-pending-orders", "new.28.al", map[string]any{"confirm_unpaid": true})
	assert.Equal(t, http.StatusForbidden, disabledRec.Code)
	agent_setting.SetConfig(prevCfg)

	// Non-eligible roles (existing agent, sub-user, admin) -> 403.
	for _, u := range []*model.User{f.agentAUser, f.subAUser, f.adminUser} {
		rec := performAppJSON(newAgentApplicationTestEngine(u), http.MethodPost, "/api/agent/application/abandon-pending-orders", "new.28.al", map[string]any{"confirm_unpaid": true})
		assert.Equal(t, http.StatusForbidden, rec.Code, "user=%s must get 403", u.Username)
	}

	// Strict JSON payload checks -> 400.
	engineB := newAgentApplicationTestEngine(f.directUserB)
	for _, rawBody := range []string{
		``,
		`{}`,
		`{"confirm_unpaid":false}`,
		`{"confirm_unpaid":"true"}`,
		`{"confirm_unpaid":null}`,
		`{"confirm_unpaid":true,"extra":1}`,
		`{"confirm_unpaid":true}{"extra":1}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/agent/application/abandon-pending-orders", bytes.NewBufferString(rawBody))
		req.Host = "new.28.al"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		engineB.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusBadRequest, rec.Code, "rawBody=%q must return 400", rawBody)
	}

	// 4. Valid self-abandon -> 200, expires caller's pending orders (both active & stale), preserves paid order, audits, and unlocks eligibility!
	abandonRec := performAppJSON(engineB, http.MethodPost, "/api/agent/application/abandon-pending-orders", "new.28.al", map[string]any{"confirm_unpaid": true})
	require.Equal(t, http.StatusOK, abandonRec.Code)
	var abandonResp struct {
		Success bool `json:"success"`
		Data    struct {
			ExpiredTopUps             int64 `json:"expired_top_ups"`
			ExpiredSubscriptionOrders int64 `json:"expired_subscription_orders"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(abandonRec.Body.Bytes(), &abandonResp))
	assert.True(t, abandonResp.Success)
	// directUserB had 2 pending top-ups (APP-OTHER-USER-B stale + B-ACTIVE-EPAY-1 active) and 1 pending sub order.
	assert.Equal(t, int64(2), abandonResp.Data.ExpiredTopUps)
	assert.Equal(t, int64(1), abandonResp.Data.ExpiredSubscriptionOrders)

	var paidCheckB model.TopUp
	require.NoError(t, f.db.Where("trade_no = ?", "B-PAID-KEEP-1").First(&paidCheckB).Error)
	assert.Equal(t, common.TopUpStatusSuccess, paidCheckB.Status)

	// Audit log recorded cleanly.
	var auditLog model.AgentAuditLog
	require.NoError(t, f.db.Where("action = ? AND actor_user_id = ?", "agent_application.abandon_pending_orders", f.directUserB.Id).Order("id desc").First(&auditLog).Error)
	assert.Contains(t, auditLog.AfterJSON, "B-ACTIVE-EPAY-1")
	assert.Contains(t, auditLog.AfterJSON, "B-ACTIVE-STRIPE-SUB-1")

	// Eligibility immediately unlocks!
	eligAfter, err := model.CheckAgentApplicationEligibility(f.directUserB.Id)
	require.NoError(t, err)
	assert.True(t, eligAfter.Eligible)
	assert.False(t, eligAfter.CanAbandonPendingOrders)

	// Idempotent second call -> 200 with 0, 0.
	abandonAgainRec := performAppJSON(engineB, http.MethodPost, "/api/agent/application/abandon-pending-orders", "new.28.al", map[string]any{"confirm_unpaid": true})
	require.Equal(t, http.StatusOK, abandonAgainRec.Code)
	var abandonAgainResp struct {
		Success bool `json:"success"`
		Data    struct {
			ExpiredTopUps             int64 `json:"expired_top_ups"`
			ExpiredSubscriptionOrders int64 `json:"expired_subscription_orders"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(abandonAgainRec.Body.Bytes(), &abandonAgainResp))
	assert.True(t, abandonAgainResp.Success)
	assert.Equal(t, int64(0), abandonAgainResp.Data.ExpiredTopUps)
	assert.Equal(t, int64(0), abandonAgainResp.Data.ExpiredSubscriptionOrders)
}
