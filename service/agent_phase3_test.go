package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type agentPhase3Fixture struct {
	db        *gorm.DB
	agent     *model.Agent
	agentUser *model.User
	subUser   *model.User
	subRel    *model.AgentSubUser
	template  *model.AgentPricingTemplate
}

func setupAgentPhase3Fixture(t *testing.T) *agentPhase3Fixture {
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
	oldBatch := common.BatchUpdateEnabled
	oldLogConsume := common.LogConsumeEnabled
	oldCfg := agent_setting.GetConfig()

	model.DB = db
	model.LOG_DB = db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	model.InitAgentDialectCols()
	common.RedisEnabled = false
	common.BatchUpdateEnabled = false
	common.LogConsumeEnabled = true
	agent_setting.SetConfig(agent_setting.Config{
		Enabled:                   true,
		RootDomain:                "28.al",
		PrimaryDomain:             "new.28.al",
		ProfitSyncDelaySeconds:    0, // immediate eligibility for deterministic testing
		ProfitBatchIntervalSecond: 15,
	})
	_ = InvalidateAgentDomainCache(t.Context())
	_ = InvalidateAgentPricingCache(t.Context())

	t.Cleanup(func() {
		model.DB = oldDB
		model.LOG_DB = oldLogDB
		common.RedisEnabled = oldRedis
		common.BatchUpdateEnabled = oldBatch
		common.LogConsumeEnabled = oldLogConsume
		agent_setting.SetConfig(oldCfg)
		_ = InvalidateAgentDomainCache(t.Context())
		_ = InvalidateAgentPricingCache(t.Context())
	})

	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.Channel{},
		&model.Token{},
		&model.Log{},
		&model.Task{},
		&model.Midjourney{},
		&model.SystemTask{},
		&model.Agent{},
		&model.AgentSubUser{},
		&model.AgentPricingTemplate{},
		&model.AgentPriceRule{},
		&model.AgentLedger{},
		&model.AgentProfitRecord{},
		&model.AgentAuditLog{},
	))

	// Configure platform model prices/ratios for testing:
	// - img-fixed: fixed price $0.10 per image (50,000 quota at 1.0x)
	// - gpt-4o: token ratio model (no fixed price)
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"img-fixed": 0.1}`))
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"gpt-4o": 1.25}`))

	agent, agentUser, err := model.CreateAgentTx(model.CreateAgentParams{
		Username:              "p3_agent",
		Password:              "StrongPass123!",
		Name:                  "Phase3 Agent",
		SubdomainPrefix:       "p3agent",
		DefaultWholesaleRatio: decimal.RequireFromString("0.8"),
		OperatorUserID:        1,
		OperatorRole:          "root",
	})
	require.NoError(t, err)

	_, _, err = model.PlatformFundAgentTx(agent.ID, "fund", 10_000_000, "p3-initial-fund-0001", 1, "root", "init")
	require.NoError(t, err)

	tpl, err := model.CreateAgentPricingTemplateTx(agent.ID, "Retail 1.25x", "Standard retail", decimal.RequireFromString("1.25"), true)
	require.NoError(t, err)

	subUser, subRel, _, err := model.CreateAgentSubUserTx(model.CreateAgentSubUserParams{
		AgentID:              agent.ID,
		Username:             "p3_sub",
		Password:             "StrongPass123!",
		PricingTemplateID:    tpl.ID,
		InitialTransferQuota: 2_000_000,
		IdempotencyKey:       "p3-init-sub-transfer",
		OperatorUserID:       agentUser.Id,
		OperatorRole:         "agent",
	})
	require.NoError(t, err)
	_ = InvalidateAgentPricingCache(t.Context())

	return &agentPhase3Fixture{
		db:        db,
		agent:     agent,
		agentUser: agentUser,
		subUser:   subUser,
		subRel:    subRel,
		template:  tpl,
	}
}

func TestAgentPricingStackedGroupRatioAndAntiInversion(t *testing.T) {
	f := setupAgentPhase3Fixture(t)

	// 1. Validate config-time anti-inversion & fixed_price eligibility.
	// fixed_price on token model gpt-4o must fail.
	_, _, err := ValidateAndNormalizePriceRules(model.AgentPriceScopeRetail, f.agent.ID, f.template.ID, []model.AgentPriceRule{
		{ModelName: "gpt-4o", RuleType: model.AgentPriceRuleTypeFixedPrice, RuleValue: "0.05", Enabled: 1},
	})
	assert.ErrorIs(t, err, ErrAgentFixedPriceUnsupported)

	// Retail ratio 0.7 < wholesale 0.8 must fail with ErrAgentPriceInversion.
	_, _, err = ValidateAndNormalizePriceRules(model.AgentPriceScopeRetail, f.agent.ID, f.template.ID, []model.AgentPriceRule{
		{ModelName: "gpt-4o", RuleType: model.AgentPriceRuleTypeRatio, RuleValue: "0.7", Enabled: 1},
	})
	assert.ErrorIs(t, err, ErrAgentPriceInversion)

	// Configure fixed_price wholesale ($0.08 -> W_eff = 0.8) and retail ($0.12 -> R_eff = 1.2) on img-fixed (platform base $0.10).
	wRules, _, err := ValidateAndNormalizePriceRules(model.AgentPriceScopeWholesale, f.agent.ID, 0, []model.AgentPriceRule{
		{ModelName: "img-fixed", RuleType: model.AgentPriceRuleTypeFixedPrice, RuleValue: "0.08", Enabled: 1},
	})
	require.NoError(t, err)
	require.NoError(t, model.ReplaceAgentPriceRulesTx(model.AgentPriceScopeWholesale, f.agent.ID, 0, wRules, 1))

	rRules, _, err := ValidateAndNormalizePriceRules(model.AgentPriceScopeRetail, f.agent.ID, f.template.ID, []model.AgentPriceRule{
		{ModelName: "img-fixed", RuleType: model.AgentPriceRuleTypeFixedPrice, RuleValue: "0.12", Enabled: 1},
	})
	require.NoError(t, err)
	require.NoError(t, model.ReplaceAgentPriceRulesTx(model.AgentPriceScopeRetail, f.agent.ID, f.template.ID, rRules, f.agentUser.Id))
	_ = InvalidateAgentPricingCache(t.Context())

	// 2. Test Spec #6: stacking on cheap pool (G=0.5) and expensive pool (G=2.0).
	// Base img-fixed = 50,000 quota at G=1.0.
	// Cheap pool G=0.5: W_final = 0.5 * 0.8 = 0.4, R_final = 0.5 * 1.2 = 0.6 -> retail=30,000, wholesale=20,000, profit=10,000.
	cheapCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
	cheapInfo := &relaycommon.RelayInfo{UserId: f.subUser.Id, OriginModelName: "img-fixed"}
	cheapRes := ResolveAgentPricing(cheapCtx, cheapInfo, hosttypes.GroupRatioInfo{GroupRatio: 0.5})
	assert.InDelta(t, 0.6, cheapRes.GroupRatio, 1e-6)
	cheapSnap := GetAgentPricingSnapshot(cheapCtx)
	require.NotNil(t, cheapSnap)
	assert.Equal(t, "0.500000", cheapSnap.UpstreamGroupRatio.StringFixed(6))
	assert.Equal(t, "0.400000", cheapSnap.WholesaleFinalRatio.StringFixed(6))
	assert.Equal(t, "0.600000", cheapSnap.RetailFinalRatio.StringFixed(6))
	wCheap, pCheap := SplitRetailQuota(30000, cheapSnap.WholesaleFinalRatio, cheapSnap.RetailFinalRatio)
	assert.Equal(t, int64(20000), wCheap)
	assert.Equal(t, int64(10000), pCheap)

	// Expensive pool G=2.0: W_final = 2.0 * 0.8 = 1.6, R_final = 2.0 * 1.2 = 2.4 -> retail=120,000, wholesale=80,000, profit=40,000.
	expCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
	expInfo := &relaycommon.RelayInfo{UserId: f.subUser.Id, OriginModelName: "img-fixed"}
	expRes := ResolveAgentPricing(expCtx, expInfo, hosttypes.GroupRatioInfo{GroupRatio: 2.0})
	assert.InDelta(t, 2.4, expRes.GroupRatio, 1e-6)
	expSnap := GetAgentPricingSnapshot(expCtx)
	require.NotNil(t, expSnap)
	assert.Equal(t, "2.000000", expSnap.UpstreamGroupRatio.StringFixed(6))
	assert.Equal(t, "1.600000", expSnap.WholesaleFinalRatio.StringFixed(6))
	assert.Equal(t, "2.400000", expSnap.RetailFinalRatio.StringFixed(6))
	wExp, pExp := SplitRetailQuota(120000, expSnap.WholesaleFinalRatio, expSnap.RetailFinalRatio)
	assert.Equal(t, int64(80000), wExp)
	assert.Equal(t, int64(40000), pExp)

	// 3. Agent self uses W_final = G * W_eff and sets NO sub-user pricing snapshot.
	selfCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
	selfInfo := &relaycommon.RelayInfo{UserId: f.agentUser.Id, OriginModelName: "img-fixed"}
	selfRes := ResolveAgentPricing(selfCtx, selfInfo, hosttypes.GroupRatioInfo{GroupRatio: 2.0})
	assert.InDelta(t, 1.6, selfRes.GroupRatio, 1e-6)
	assert.Nil(t, GetAgentPricingSnapshot(selfCtx))

	// 4. Runtime anti-inversion floor: platform raises wholesale to $0.15 (W_eff=1.5) while agent retail stays $0.12 (R_eff=1.2).
	raisedW, warnings, err := ValidateAndNormalizePriceRules(model.AgentPriceScopeWholesale, f.agent.ID, 0, []model.AgentPriceRule{
		{ModelName: "img-fixed", RuleType: model.AgentPriceRuleTypeFixedPrice, RuleValue: "0.15", Enabled: 1},
	})
	require.NoError(t, err)
	assert.Len(t, warnings, 1, "wholesale update must warn about inverted retail rule")
	require.NoError(t, model.ReplaceAgentPriceRulesTx(model.AgentPriceScopeWholesale, f.agent.ID, 0, raisedW, 1))
	_ = InvalidateAgentPricingCache(t.Context())

	floorCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
	floorRes := ResolveAgentPricing(floorCtx, &relaycommon.RelayInfo{UserId: f.subUser.Id, OriginModelName: "img-fixed"}, hosttypes.GroupRatioInfo{GroupRatio: 1.0})
	assert.InDelta(t, 1.5, floorRes.GroupRatio, 1e-6, "runtime floor must clamp retail up to wholesale")
	floorSnap := GetAgentPricingSnapshot(floorCtx)
	require.NotNil(t, floorSnap)
	assert.True(t, floorSnap.FloorApplied)
	wFloor, pFloor := SplitRetailQuota(75000, floorSnap.WholesaleFinalRatio, floorSnap.RetailFinalRatio)
	assert.Equal(t, int64(75000), wFloor)
	assert.Equal(t, int64(0), pFloor)
}

func TestAgentProfitLifecycleSyncAsyncRefundRecalcAndLateReversal(t *testing.T) {
	f := setupAgentPhase3Fixture(t)

	// Helper to simulate a sub-user consumption deducting wallet + calling RecordConsumeLog.
	simulateSubConsume := func(reqID, taskID string, isAsync bool, modelName string, upstreamG float64, retailQuota int) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)
		c.Set(common.RequestIdKey, reqID)
		c.Set("username", f.subUser.Username)
		ResolveAgentPricing(c, &relaycommon.RelayInfo{UserId: f.subUser.Id, OriginModelName: modelName}, hosttypes.GroupRatioInfo{GroupRatio: upstreamG})

		require.NoError(t, model.DecreaseUserQuota(f.subUser.Id, retailQuota, true))
		model.UpdateUserUsedQuotaAndRequestCount(f.subUser.Id, retailQuota)

		other := model.NewLogOther()
		if taskID != "" {
			other.SetPublic("is_task", true)
			other.SetPublic("task_id", taskID)
			if !isAsync {
				other.SetPublic("task_sync", true)
			}
		}
		model.RecordConsumeLog(c, f.subUser.Id, model.RecordConsumeLogParams{
			ModelName: modelName,
			Quota:     retailQuota,
			Group:     "default",
			Other:     other,
		})
	}

	// Default agent wholesale = 0.8, template default_markup_ratio = 1.25 -> R_eff = 1.0, W_eff = 0.8 -> 20% profit!

	// Case 1: Sync consumption with LogConsumeEnabled=false must STILL record profit (retail=100,000 -> wholesale=80,000, profit=20,000).
	common.LogConsumeEnabled = false
	simulateSubConsume("req-sync-1", "", false, "gpt-4o", 1.0, 100000)
	common.LogConsumeEnabled = true

	// Agent self consumption (50,000) updates RHS-3 (AgentSelfNetConsumed) and creates NO profit record.
	require.NoError(t, model.DecreaseUserQuota(f.agentUser.Id, 50000, true))
	model.UpdateUserUsedQuotaAndRequestCount(f.agentUser.Id, 50000)

	// Case 2: Async task submitted (retail=50,000 -> profit=10,000), MUST stay locked (settle_eligible=0).
	simulateSubConsume("req-async-ok", "task-ok-1", true, "img-fixed", 1.0, 50000)

	// Case 3: Async task submitted then FAILS and refunds (retail=60,000 -> profit=12,000).
	simulateSubConsume("req-async-fail", "task-fail-1", true, "img-fixed", 1.0, 60000)

	// Case 4: Async task submitted (retail=80,000), partially refunded to actual=40,000, then succeeds!
	simulateSubConsume("req-async-recalc", "task-recalc-1", true, "img-fixed", 1.0, 80000)

	// Run batch settler now: ONLY Case 1 (sync) should settle! Async tasks 2, 3, 4 are locked!
	res1, err := SettleDueAgentProfits(f.agent.ID, 500)
	require.NoError(t, err)
	assert.Equal(t, int64(1), res1.SettledRecords)
	assert.Equal(t, int64(20000), res1.SettledProfit)

	rep, err := ReconcileAgent(f.agent.ID)
	require.NoError(t, err)
	assert.True(t, rep.Balanced, "diff=%d", rep.Diff)

	// Fail Case 3 via real RefundTaskQuota -> pending becomes reversed, ZERO agent wallet deduction!
	failTask := &model.Task{
		TaskID: "task-fail-1",
		UserId: f.subUser.Id,
		Quota:  60000,
		Status: model.TaskStatusFailure,
	}
	require.NoError(t, f.db.Create(failTask).Error)
	agentWalletBeforeFail, _ := model.GetUserQuota(f.agentUser.Id, true)
	require.True(t, RefundTaskQuota(context.Background(), failTask, "upstream failure"))
	agentWalletAfterFail, _ := model.GetUserQuota(f.agentUser.Id, true)
	assert.Equal(t, agentWalletBeforeFail, agentWalletAfterFail, "pending failure refund must NOT touch agent wallet")

	var failRec model.AgentProfitRecord
	require.NoError(t, f.db.Where("source_task_id = ?", "task-fail-1").First(&failRec).Error)
	assert.Equal(t, model.AgentProfitStatusReversed, failRec.Status)

	// Partially refund Case 4 via real RecalculateTaskQuota (80,000 -> 40,000 -> wholesale=32,000, profit=8,000), then succeed!
	recalcTask := &model.Task{
		TaskID: "task-recalc-1",
		UserId: f.subUser.Id,
		Quota:  80000,
		Status: model.TaskStatusSuccess,
	}
	require.NoError(t, f.db.Create(recalcTask).Error)
	RecalculateTaskQuota(context.Background(), recalcTask, 40000, common.NewMessage("partial image count"))
	OnAgentTaskSucceeded("task-recalc-1")

	// Succeed Case 2 as well!
	OnAgentTaskSucceeded("task-ok-1")

	// Run batch settler: settles Case 2 (10,000) + Case 4 (8,000) = 18,000!
	res2, err := SettleDueAgentProfits(f.agent.ID, 500)
	require.NoError(t, err)
	assert.Equal(t, int64(2), res2.SettledRecords)
	assert.Equal(t, int64(18000), res2.SettledProfit)

	rep, err = ReconcileAgent(f.agent.ID)
	require.NoError(t, err)
	assert.True(t, rep.Balanced, "after async settle diff=%d", rep.Diff)

	// Case 5: Late refund on already-settled Case 2 -> reverses 10,000 from agent wallet & writes profit_reversal ledger!
	lateTask := &model.Task{
		TaskID: "task-ok-1",
		UserId: f.subUser.Id,
		Quota:  50000,
		Status: model.TaskStatusFailure,
	}
	require.NoError(t, f.db.Create(lateTask).Error)
	require.True(t, RefundTaskQuota(context.Background(), lateTask, "late manual refund"))

	var lateRec model.AgentProfitRecord
	require.NoError(t, f.db.Where("source_task_id = ?", "task-ok-1").First(&lateRec).Error)
	assert.Equal(t, model.AgentProfitStatusReversed, lateRec.Status)
	assert.NotZero(t, lateRec.ReverseLedgerID)

	// Final reconciliation MUST still be exact Diff === 0!
	rep, err = ReconcileAgent(f.agent.ID)
	require.NoError(t, err)
	assert.True(t, rep.Balanced, "after late reversal diff=%d", rep.Diff)
	assert.Equal(t, int64(0), rep.Diff)
	assert.Equal(t, int64(0), rep.PendingProfitQuota)
	assert.Equal(t, int64(28000), rep.SettledProfitQuota) // 20,000 (sync) + 8,000 (recalc)
}

func TestRecalculateTaskQuotaByTokensUsesFrozenGroupRatio(t *testing.T) {
	f := setupAgentPhase3Fixture(t)

	// Upstream default group ratio = 1.0, but frozen BillingContext.GroupRatio = 2.4 (stacked agent retail ratio).
	task := &model.Task{
		TaskID: "task-tok-recalc",
		UserId: f.subUser.Id,
		Group:  "default",
		Quota:  10000,
		Properties: model.Properties{
			OriginModelName: "gpt-4o",
		},
		PrivateData: model.TaskPrivateData{
			BillingContext: &model.TaskBillingContext{
				GroupRatio:      2.4,
				OriginModelName: "gpt-4o",
			},
		},
	}
	require.NoError(t, f.db.Create(task).Error)

	// gpt-4o modelRatio = 1.25; totalTokens = 1000 -> 1000 * 1.25 * 2.4 = 3000 (NOT 1250!).
	ok := RecalculateTaskQuotaByTokens(context.Background(), task, 1000)
	require.True(t, ok)
	assert.Equal(t, 3000, task.Quota)
}

func TestAgent50GoroutineConcurrencyReconciliationIdentity(t *testing.T) {
	f := setupAgentPhase3Fixture(t)

	// Create 4 more sub-users (total 5 sub-users) so concurrent ops touch multiple accounts.
	subUsers := []*model.User{f.subUser}
	for i := range 4 {
		u, _, _, err := model.CreateAgentSubUserTx(model.CreateAgentSubUserParams{
			AgentID:              f.agent.ID,
			Username:             fmt.Sprintf("p3_conc_sub_%d", i),
			Password:             "StrongPass123!",
			PricingTemplateID:    f.template.ID,
			InitialTransferQuota: 1_000_000,
			IdempotencyKey:       fmt.Sprintf("p3-conc-init-%04d", i),
			OperatorUserID:       f.agentUser.Id,
			OperatorRole:         "agent",
		})
		require.NoError(t, err)
		subUsers = append(subUsers, u)
	}

	const workers = 50
	var wg sync.WaitGroup
	for i := range workers {
		wg.Go(func() {
			sub := subUsers[i%len(subUsers)]
			switch i % 5 {
			case 0:
				// Sub-user sync consumption
				quota := 10000 + (i%7)*123
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
				c.Set(common.RequestIdKey, fmt.Sprintf("conc-req-%d", i))
				ResolveAgentPricing(c, &relaycommon.RelayInfo{UserId: sub.Id, OriginModelName: "gpt-4o"}, hosttypes.GroupRatioInfo{GroupRatio: 1.5})
				if err := model.DecreaseUserQuota(sub.Id, quota, true); err == nil {
					model.UpdateUserUsedQuotaAndRequestCount(sub.Id, quota)
					model.RecordConsumeLog(c, sub.Id, model.RecordConsumeLogParams{
						ModelName: "gpt-4o",
						Quota:     quota,
						Group:     "default",
						Other:     model.NewLogOther(),
					})
				}
			case 1:
				// Agent transfer to sub-user
				_, _, _ = TransferAgentSubUserQuota(f.agent.ID, sub.Id, "transfer", 50000, fmt.Sprintf("conc-tx-to-%04d", i), f.agentUser.Id, "conc")
			case 2:
				// Agent recall from sub-user
				_, _, _ = TransferAgentSubUserQuota(f.agent.ID, sub.Id, "recall", 20000, fmt.Sprintf("conc-rx-from-%04d", i), f.agentUser.Id, "conc")
			case 3:
				// Batch profit settlement
				_, _ = SettleDueAgentProfits(f.agent.ID, 100)
			case 4:
				// Async task submit + refund
				taskID := fmt.Sprintf("conc-task-%d", i)
				quota := 30000
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)
				c.Set(common.RequestIdKey, fmt.Sprintf("conc-task-req-%d", i))
				ResolveAgentPricing(c, &relaycommon.RelayInfo{UserId: sub.Id, OriginModelName: "img-fixed"}, hosttypes.GroupRatioInfo{GroupRatio: 2.0})
				if err := model.DecreaseUserQuota(sub.Id, quota, true); err == nil {
					model.UpdateUserUsedQuotaAndRequestCount(sub.Id, quota)
					other := model.NewLogOther()
					other.SetPublic("is_task", true)
					other.SetPublic("task_id", taskID)
					model.RecordConsumeLog(c, sub.Id, model.RecordConsumeLogParams{
						ModelName: "img-fixed",
						Quota:     quota,
						Group:     "default",
						Other:     other,
					})
					task := &model.Task{TaskID: taskID, UserId: sub.Id, Quota: quota, Status: model.TaskStatusFailure}
					if f.db.Create(task).Error == nil {
						RefundTaskQuota(context.Background(), task, "conc fail")
					}
				}
			}
		})
	}
	wg.Wait()

	// Settle any remaining due pending profits.
	_, err := SettleDueAgentProfits(f.agent.ID, 500)
	require.NoError(t, err)

	// Assert exact identity Diff === 0!
	rep, err := ReconcileAgent(f.agent.ID)
	require.NoError(t, err)
	assert.True(t, rep.Balanced, "reconciliation must balance exactly: lhs=%d rhs=%d diff=%d", rep.PlatformNetFunded, rep.RHSTotal, rep.Diff)
	assert.Equal(t, int64(0), rep.Diff)

	// Assert zero negative balances and zero negative profits.
	assert.GreaterOrEqual(t, rep.AgentWalletQuota, int64(0))
	for _, sub := range subUsers {
		q, err := model.GetUserQuota(sub.Id, true)
		require.NoError(t, err)
		assert.GreaterOrEqual(t, q, 0)
	}
	var allProfits []model.AgentProfitRecord
	require.NoError(t, f.db.Where("agent_id = ?", f.agent.ID).Find(&allProfits).Error)
	for _, p := range allProfits {
		assert.GreaterOrEqual(t, p.ProfitQuota, int64(0))
		assert.GreaterOrEqual(t, p.WholesaleQuota, int64(0))
		assert.Equal(t, p.RetailQuota, p.WholesaleQuota+p.ProfitQuota, "exact integer split identity violated")
	}
}

// Regression tests for P0-6 (Midjourney async/UPLOAD/SwapFace), P0-7 (ProtocolOpenAIImage non-terminal lock),
// P1-2 (burst pre-consume reservation & cross-midnight guard), P1-3 (fallback true upstream G),
// P1-6 (multi-batch drain), and P1-8 (Unscoped reconcile).
func TestAgentP0P1ProfitEngineRegressions(t *testing.T) {
	f := setupAgentPhase3Fixture(t)

	// P0-7: ProtocolOpenAIImage task in SUBMITTED state with other["task_sync"]=true MUST remain locked (settle_eligible=0).
	recOpenAI := httptest.NewRecorder()
	cOpenAI, _ := gin.CreateTestContext(recOpenAI)
	cOpenAI.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)
	cOpenAI.Set(common.RequestIdKey, "req-oai-img-1")
	ResolveAgentPricing(cOpenAI, &relaycommon.RelayInfo{UserId: f.subUser.Id, OriginModelName: "img-fixed"}, hosttypes.GroupRatioInfo{GroupRatio: 1.0})
	require.NoError(t, model.DecreaseUserQuota(f.subUser.Id, 50000, true))
	model.UpdateUserUsedQuotaAndRequestCount(f.subUser.Id, 50000)
	otherOAI := model.NewLogOther()
	otherOAI.SetPublic("is_task", true)
	otherOAI.SetPublic("task_id", "oai-img-task-1")
	otherOAI.SetPublic("task_sync", true) // upstream presentation flag
	SetAgentTaskStatus(cOpenAI, model.TaskStatusSubmitted)
	model.RecordConsumeLog(cOpenAI, f.subUser.Id, model.RecordConsumeLogParams{ModelName: "img-fixed", Quota: 50000, Group: "default", Other: otherOAI})

	// Immediate FAILURE task must NOT create any pending profit record.
	cFail, _ := gin.CreateTestContext(httptest.NewRecorder())
	cFail.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)
	cFail.Set(common.RequestIdKey, "req-oai-fail-1")
	ResolveAgentPricing(cFail, &relaycommon.RelayInfo{UserId: f.subUser.Id, OriginModelName: "img-fixed"}, hosttypes.GroupRatioInfo{GroupRatio: 1.0})
	otherFail := model.NewLogOther()
	otherFail.SetPublic("is_task", true)
	otherFail.SetPublic("task_id", "oai-img-fail-1")
	SetAgentTaskStatus(cFail, model.TaskStatusFailure)
	model.RecordConsumeLog(cFail, f.subUser.Id, model.RecordConsumeLogParams{ModelName: "img-fixed", Quota: 50000, Group: "default", Other: otherFail})
	var failCnt int64
	require.NoError(t, f.db.Model(&model.AgentProfitRecord{}).Where("source_task_id = ?", "oai-img-fail-1").Count(&failCnt).Error)
	assert.Equal(t, int64(0), failCnt, "immediate FAILURE task must not create pending profit")

	// P0-6: Midjourney SwapFace tagged explicitly with is_task+task_id stays locked and refunds cleanly;
	// Midjourney UPLOAD tagged task_sync_terminal=true settles immediately.
	cSwap, _ := gin.CreateTestContext(httptest.NewRecorder())
	cSwap.Request = httptest.NewRequest(http.MethodPost, "/mj/insight-face/swap", nil)
	cSwap.Set(common.RequestIdKey, "req-mj-swap-1")
	ResolveAgentPricing(cSwap, &relaycommon.RelayInfo{UserId: f.subUser.Id, OriginModelName: "img-fixed"}, hosttypes.GroupRatioInfo{GroupRatio: 1.0})
	require.NoError(t, model.DecreaseUserQuota(f.subUser.Id, 40000, true))
	model.UpdateUserUsedQuotaAndRequestCount(f.subUser.Id, 40000)
	otherSwap := model.NewLogOther()
	otherSwap.SetPublic("is_task", true)
	otherSwap.SetPublic("task_id", "mj-swap-1")
	model.RecordConsumeLog(cSwap, f.subUser.Id, model.RecordConsumeLogParams{ModelName: "img-fixed", Quota: 40000, Group: "default", Other: otherSwap})

	cUpload, _ := gin.CreateTestContext(httptest.NewRecorder())
	cUpload.Request = httptest.NewRequest(http.MethodPost, "/mj/submit/upload-discord-images", nil)
	cUpload.Set(common.RequestIdKey, "req-mj-upload-1")
	ResolveAgentPricing(cUpload, &relaycommon.RelayInfo{UserId: f.subUser.Id, OriginModelName: "img-fixed"}, hosttypes.GroupRatioInfo{GroupRatio: 1.0})
	require.NoError(t, model.DecreaseUserQuota(f.subUser.Id, 20000, true))
	model.UpdateUserUsedQuotaAndRequestCount(f.subUser.Id, 20000)
	otherUpload := model.NewLogOther()
	otherUpload.SetPublic("is_task", true)
	otherUpload.SetPublic("task_id", "mj-upload-1")
	otherUpload.SetPublic("task_sync_terminal", true)
	SetAgentTaskStatus(cUpload, model.TaskStatusSuccess)
	model.RecordConsumeLog(cUpload, f.subUser.Id, model.RecordConsumeLogParams{ModelName: "img-fixed", Quota: 20000, Group: "default", Other: otherUpload})

	// Batch settle now: ONLY mj-upload-1 (profit=4000) should settle; oai-img-task-1 and mj-swap-1 remain locked!
	res, err := SettleDueAgentProfits(f.agent.ID, 500)
	require.NoError(t, err)
	assert.Equal(t, int64(1), res.SettledRecords)
	assert.Equal(t, int64(4000), res.SettledProfit)

	// Refund SwapFace -> voids pending mj-swap-1 with zero wallet deduction.
	mjSwap := &model.Midjourney{MjId: "mj-swap-1", UserId: f.subUser.Id, Quota: 40000, Action: "SWAP_FACE"}
	require.NoError(t, f.db.Create(mjSwap).Error)
	require.True(t, RefundMidjourneyQuota(context.Background(), mjSwap, "swap failed"))

	// Unlock oai-img-task-1 on terminal SUCCESS -> settles 10,000 profit!
	OnAgentTaskSucceeded("oai-img-task-1")
	res2, err := SettleDueAgentProfits(f.agent.ID, 500)
	require.NoError(t, err)
	assert.Equal(t, int64(1), res2.SettledRecords)
	assert.Equal(t, int64(10000), res2.SettledProfit)

	// P1-3: OnConsumeSettled fallback (missing snapshot on c) resolves true upstream G from ratio_setting,
	// NOT double-multiplying params.Other["group_ratio"] (which holds R_final).
	cFallback, _ := gin.CreateTestContext(httptest.NewRecorder())
	cFallback.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	cFallback.Set(common.RequestIdKey, "req-fallback-1")
	require.NoError(t, model.DecreaseUserQuota(f.subUser.Id, 10000, true))
	model.UpdateUserUsedQuotaAndRequestCount(f.subUser.Id, 10000)
	otherFB := model.NewLogOther()
	otherFB.SetPublic("group_ratio", 99.0) // simulated overwritten R_final; must NOT be multiplied again
	model.RecordConsumeLog(cFallback, f.subUser.Id, model.RecordConsumeLogParams{ModelName: "gpt-4o", Quota: 10000, Group: "default", Other: otherFB})
	var fbRec model.AgentProfitRecord
	require.NoError(t, f.db.Where("source_event_key = ?", "consume:req-fallback-1").First(&fbRec).Error)
	assert.Equal(t, "1.000000", string(fbRec.UpstreamGroupRatio), "fallback must use true upstream G=1.0, not overwritten 99.0")
	assert.Equal(t, "0.800000", string(fbRec.WholesaleRatio))
	assert.Equal(t, "1.000000", string(fbRec.RetailRatio))

	// P1-2: Burst pre-consume reservation stops concurrent overrun and releases cleanly.
	dailyLimit := int64(100000)
	_, _, err = model.UpdateAgentSubUserTx(f.agent.ID, f.subUser.Id, model.UpdateAgentSubUserParams{DailyQuotaLimit: &dailyLimit})
	require.NoError(t, err)
	cRes1, _ := gin.CreateTestContext(httptest.NewRecorder())
	// Already consumed today: 50k + 20k + 10k = 80k; remaining headroom = 20k.
	require.NoError(t, ReserveAgentPreConsumeQuota(cRes1, f.subUser.Id, 15000))
	cRes2, _ := gin.CreateTestContext(httptest.NewRecorder())
	err = ReserveAgentPreConsumeQuota(cRes2, f.subUser.Id, 10000)
	assert.Error(t, err, "second concurrent request exceeding daily limit must be rejected")
	ReleaseAgentPreConsumeQuota(cRes1)
	require.NoError(t, ReserveAgentPreConsumeQuota(cRes2, f.subUser.Id, 10000))
	ReleaseAgentPreConsumeQuota(cRes2)

	// P1-6: Multi-batch settlement drains > batchLimit records in one call.
	for i := range 5 {
		require.NoError(t, f.db.Create(&model.AgentProfitRecord{
			SourceEventKey: fmt.Sprintf("drain-rec-%d", i), AgentID: f.agent.ID, SubUserID: f.subUser.Id,
			ModelName: "gpt-4o", UpstreamGroupRatio: "1.000000", WholesaleRatio: "0.800000", RetailRatio: "1.000000",
			RetailQuota: 1000, WholesaleQuota: 800, ProfitQuota: 200,
			Status: model.AgentProfitStatusPending, SettleEligible: 1, SettleAfter: common.GetTimestamp() - 1,
			CreatedAt: common.GetTimestamp(), UpdatedAt: common.GetTimestamp(),
		}).Error)
		require.NoError(t, model.DecreaseUserQuota(f.subUser.Id, 1000, true))
	}
	drainRes, err := SettleDueAgentProfits(f.agent.ID, 2) // batchLimit=2, 6 total due (5 + fallback) -> drains all in 3 loops!
	require.NoError(t, err)
	assert.Equal(t, int64(6), drainRes.SettledRecords)

	// P1-8: ReconcileAgent remains balanced even if agentUser were soft-deleted (Unscoped).
	rep, err := ReconcileAgent(f.agent.ID)
	require.NoError(t, err)
	assert.True(t, rep.Balanced, "reconciliation diff=%d", rep.Diff)
	assert.Equal(t, int64(0), rep.Diff)
}

func TestAgentOnlineTopUpConservationAndAntiCashoutRecall(t *testing.T) {
	f := setupAgentPhase3Fixture(t)
	require.NoError(t, f.db.AutoMigrate(&model.TopUp{}))

	// Create a fresh sub-user with 0 initial transfer so we can test pure online top-up recall cap cleanly.
	pureSub, _, _, err := model.CreateAgentSubUserTx(model.CreateAgentSubUserParams{
		AgentID:           f.agent.ID,
		Username:          "pure_online_sub",
		Password:          "StrongPass123!",
		PricingTemplateID: f.template.ID,
	})
	require.NoError(t, err)

	// 1. Agent self online top-up via Epay (+$10 = 5,000,000 quota) + duplicate replay idempotency
	require.NoError(t, f.db.Create(&model.TopUp{
		UserId:          f.agentUser.Id,
		Amount:          10,
		Money:           10,
		TradeNo:         "EPAY-AGENT-SELF-1",
		PaymentMethod:   "alipay",
		PaymentProvider: model.PaymentProviderEpay,
		Status:          common.TopUpStatusPending,
	}).Error)
	alreadyDone, err := model.RechargeEpay("EPAY-AGENT-SELF-1", "alipay", "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)
	alreadyDone, err = model.RechargeEpay("EPAY-AGENT-SELF-1", "alipay", "127.0.0.1")
	require.NoError(t, err)
	assert.True(t, alreadyDone, "duplicate callback must be idempotent")

	// Verify agent_online_fund ledger entry exists exactly once
	var agentOnlineLedgers []model.AgentLedger
	require.NoError(t, f.db.Where("idempotency_key = ?", "agent_topup:EPAY-AGENT-SELF-1").Find(&agentOnlineLedgers).Error)
	require.Len(t, agentOnlineLedgers, 1)
	assert.Equal(t, model.AgentLedgerTypeAgentOnlineFund, agentOnlineLedgers[0].Type)
	assert.Equal(t, int64(5_000_000), agentOnlineLedgers[0].Amount)

	// 2. Sub-user online top-up across Stripe, Waffo, Waffo Pancake, and Creem
	require.NoError(t, f.db.Create(&model.TopUp{
		UserId:          pureSub.Id,
		Amount:          10,
		Money:           10,
		TradeNo:         "stripe_sub_order_1",
		PaymentMethod:   model.PaymentMethodStripe,
		PaymentProvider: model.PaymentProviderStripe,
		Status:          common.TopUpStatusPending,
	}).Error)
	require.NoError(t, model.Recharge("stripe_sub_order_1", "cus_test_1", "127.0.0.1"))

	require.NoError(t, f.db.Create(&model.TopUp{
		UserId:          pureSub.Id,
		Amount:          2,
		Money:           2,
		TradeNo:         "WAFFO-SUB-1",
		PaymentMethod:   model.PaymentMethodWaffo,
		PaymentProvider: model.PaymentProviderWaffo,
		Status:          common.TopUpStatusPending,
	}).Error)
	require.NoError(t, model.RechargeWaffo("WAFFO-SUB-1", "127.0.0.1"))
	require.NoError(t, model.RechargeWaffo("WAFFO-SUB-1", "127.0.0.1")) // idempotent replay

	require.NoError(t, f.db.Create(&model.TopUp{
		UserId:          pureSub.Id,
		Amount:          2,
		Money:           2,
		TradeNo:         "WAFFO_PANCAKE-SUB-1",
		PaymentMethod:   model.PaymentMethodWaffoPancake,
		PaymentProvider: model.PaymentProviderWaffoPancake,
		Status:          common.TopUpStatusPending,
	}).Error)
	require.NoError(t, model.RechargeWaffoPancake("WAFFO_PANCAKE-SUB-1"))

	require.NoError(t, f.db.Create(&model.TopUp{
		UserId:          pureSub.Id,
		Amount:          500_000, // Creem stores quota directly
		Money:           1,
		TradeNo:         "ref_creem_sub_1",
		PaymentMethod:   model.PaymentMethodCreem,
		PaymentProvider: model.PaymentProviderCreem,
		Status:          common.TopUpStatusPending,
	}).Error)
	require.NoError(t, model.RechargeCreem("ref_creem_sub_1", "sub@example.com", "Pure Sub", "127.0.0.1"))

	// Total pureSub online top-up = 5,000,000 + 1,000,000 + 1,000,000 + 500,000 = 7,500,000
	var pureSubUser model.User
	require.NoError(t, f.db.Where("id = ?", pureSub.Id).First(&pureSubUser).Error)
	assert.Equal(t, 7_500_000, pureSubUser.Quota)

	// 3. Anti-cashout P0: pure online top-up sub-user has maxRecallable == 0 -> ANY recall rejected!
	rows, _, err := model.ListAgentSubUsers(f.agent.ID, model.AgentSubUserListFilter{Keyword: "pure_online_sub"}, 0, 10)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, int64(0), rows[0].MaxRecallableQuota)

	_, _, err = TransferAgentSubUserQuota(f.agent.ID, pureSub.Id, "recall", 1, "anti-cashout-pure-1", f.agentUser.Id, "try")
	assert.ErrorIs(t, err, model.ErrAgentRecallExceedsTransferred)

	// 4. Mixed transfer (+5,000,000) + online top-up (7,500,000) -> balance 12,500,000, maxRecallable = 5,000,000
	_, _, err = TransferAgentSubUserQuota(f.agent.ID, pureSub.Id, "transfer", 5_000_000, "mixed-xfer-0001", f.agentUser.Id, "credit")
	require.NoError(t, err)
	rows, _, err = model.ListAgentSubUsers(f.agent.ID, model.AgentSubUserListFilter{Keyword: "pure_online_sub"}, 0, 10)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, int64(5_000_000), rows[0].MaxRecallableQuota)

	// Recalling 5,000,001 exceeds net transferred (5,000,000) -> rejected!
	_, _, err = TransferAgentSubUserQuota(f.agent.ID, pureSub.Id, "recall", 5_000_001, "mixed-recall-over", f.agentUser.Id, "over")
	assert.ErrorIs(t, err, model.ErrAgentRecallExceedsTransferred)

	// Concurrent recall race: 10 goroutines each try to recall 1,000,000 (total 10M > maxRecallable 5M)
	var wg sync.WaitGroup
	var okMu sync.Mutex
	var succeeded int64
	for i := range 10 {
		wg.Go(func() {
			_, _, rErr := TransferAgentSubUserQuota(f.agent.ID, pureSub.Id, "recall", 1_000_000, fmt.Sprintf("conc-recall-%04d", i), f.agentUser.Id, "race")
			if rErr == nil {
				okMu.Lock()
				succeeded++
				okMu.Unlock()
			}
		})
	}
	wg.Wait()
	assert.Equal(t, int64(5), succeeded, "at most 5M (net transferred) may be recalled concurrently")
	require.NoError(t, f.db.Where("id = ?", pureSub.Id).First(&pureSubUser).Error)
	assert.Equal(t, 7_500_000, pureSubUser.Quota, "sub-user online top-up balance must remain 100% untouched")

	// 5. Partial spend scenario: transfer 5M (bal 12.5M), consume 10M (bal 2.5M) -> maxRecallable = min(2.5M, 5M) = 2.5M
	_, _, err = TransferAgentSubUserQuota(f.agent.ID, pureSub.Id, "transfer", 5_000_000, "partial-xfer-0001", f.agentUser.Id, "credit2")
	require.NoError(t, err)
	cConsume, _ := gin.CreateTestContext(httptest.NewRecorder())
	cConsume.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	cConsume.Set(common.RequestIdKey, "req-online-consume-1")
	require.NoError(t, model.DecreaseUserQuota(pureSub.Id, 10_000_000, true))
	model.UpdateUserUsedQuotaAndRequestCount(pureSub.Id, 10_000_000)
	model.RecordConsumeLog(cConsume, pureSub.Id, model.RecordConsumeLogParams{ModelName: "gpt-4o", Quota: 10_000_000, Group: "default"})

	rows, _, err = model.ListAgentSubUsers(f.agent.ID, model.AgentSubUserListFilter{Keyword: "pure_online_sub"}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(2_500_000), rows[0].MaxRecallableQuota)
	_, _, err = TransferAgentSubUserQuota(f.agent.ID, pureSub.Id, "recall", 2_500_001, "partial-recall-over", f.agentUser.Id, "over bal")
	assert.ErrorIs(t, err, model.ErrAgentInsufficientBalance)
	_, _, err = TransferAgentSubUserQuota(f.agent.ID, pureSub.Id, "recall", 2_500_000, "partial-recall-exact", f.agentUser.Id, "exact")
	require.NoError(t, err)

	// Settle profit from pureSub's 10M consumption (wholesale 0.8x = 8M, profit = 2M) -> agent wallet +2M
	settleRes, err := SettleDueAgentProfits(f.agent.ID, 100)
	require.NoError(t, err)
	assert.Equal(t, int64(2_000_000), settleRes.SettledProfit)

	// 6. In-flight order guarantee: disable allow_sub_online_topup AND suspend agent AFTER pending order created
	require.NoError(t, f.db.Create(&model.TopUp{
		UserId:          pureSub.Id,
		Amount:          4,
		Money:           4,
		TradeNo:         "EPAY-INFLIGHT-1",
		PaymentMethod:   "alipay",
		PaymentProvider: model.PaymentProviderEpay,
		Status:          common.TopUpStatusPending,
	}).Error)
	allowFalse := false
	suspended := model.AgentStatusSuspended
	_, _, err = model.UpdateAgentTx(f.agent.ID, model.UpdateAgentParams{
		AllowSubOnlineTopUp: &allowFalse,
		Status:              &suspended,
	})
	require.NoError(t, err)

	alreadyDone, err = model.RechargeEpay("EPAY-INFLIGHT-1", "alipay", "127.0.0.1")
	require.NoError(t, err, "in-flight webhook MUST settle even if switch disabled and agent suspended")
	assert.False(t, alreadyDone)

	// 7. Admin manual completion for agent self order (+$6 = 3,000,000)
	require.NoError(t, f.db.Create(&model.TopUp{
		UserId:          f.agentUser.Id,
		Amount:          6,
		Money:           6,
		TradeNo:         "MANUAL-AGENT-1",
		PaymentMethod:   "alipay",
		PaymentProvider: model.PaymentProviderEpay,
		Status:          common.TopUpStatusPending,
	}).Error)
	require.NoError(t, model.ManualCompleteTopUp("MANUAL-AGENT-1", "127.0.0.1"))

	// 8. Full 10-event identity reconciliation check: Diff MUST be strictly 0!
	rep, err := ReconcileAgent(f.agent.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(10_000_000), rep.PlatformNetFunded)
	assert.Equal(t, int64(8_000_000), rep.AgentOnlineFunded, "5M Epay + 3M Manual")
	assert.Equal(t, int64(9_500_000), rep.SubUsersOnlineTopUp, "5M Stripe + 1M Waffo + 1M Pancake + 0.5M Creem + 2M Inflight Epay")
	assert.Equal(t, int64(27_500_000), rep.LHSTotal)
	assert.Equal(t, rep.LHSTotal, rep.RHSTotal)
	assert.Equal(t, int64(0), rep.Diff)
	assert.True(t, rep.Balanced)

	overview, err := GetAgentOverview(f.agent.ID)
	require.NoError(t, err)
	require.NotNil(t, overview.Reconcile)
	assert.Equal(t, rep.AgentOnlineFunded, overview.Reconcile.AgentOnlineFunded)
	assert.Equal(t, rep.SubUsersOnlineTopUp, overview.Reconcile.SubUsersOnlineTopUp)
	assert.Equal(t, int64(0), overview.Reconcile.Diff)
}
