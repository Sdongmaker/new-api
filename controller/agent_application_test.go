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
	engine.GET("/api/agent/application/mine", AgentListMyApplications)
	engine.POST("/api/agent/application", AgentSubmitApplication)
	engine.POST("/api/agent/application/:id/withdraw", AgentWithdrawApplication)
	engine.GET("/api/admin/agent-applications", AdminListAgentApplications)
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

	// Pending prefix is NOT locked globally: directUserB can also submit desired_prefix "studio-alpha".
	recB := performAppJSON(newAgentApplicationTestEngine(f.directUserB), http.MethodPost, "/api/agent/application", "new.28.al", map[string]any{
		"desired_name":   "Studio B",
		"desired_prefix": "studio-alpha",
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
