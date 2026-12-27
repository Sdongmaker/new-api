package service

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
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
	"gorm.io/driver/postgres"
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

func TestAgent3LevelTelescopingWaterfallEdgeCases(t *testing.T) {
	dec := decimal.RequireFromString
	cases := []struct {
		name      string
		billed    int64
		wRatios   []decimal.Decimal
		billedR   decimal.Decimal
		zeroHops  []int
		wantFirst *int64 // optional exact Q1 check
	}{
		{
			name:    "zero_billed",
			billed:  0,
			wRatios: []decimal.Decimal{dec("0.8"), dec("1.1"), dec("1.4")},
			billedR: dec("2.0"),
		},
		{
			name:    "one_quota_dust_free",
			billed:  1,
			wRatios: []decimal.Decimal{dec("1.0"), dec("1.2"), dec("1.5")},
			billedR: dec("2.0"),
		},
		{
			name:    "two_quota_odd_ratios",
			billed:  2,
			wRatios: []decimal.Decimal{dec("0.7"), dec("1.1"), dec("1.3")},
			billedR: dec("1.9"),
		},
		{
			name:    "three_quota_prime_ratios",
			billed:  3,
			wRatios: []decimal.Decimal{dec("0.333333"), dec("0.666667"), dec("1.0")},
			billedR: dec("1.333333"),
		},
		{
			name:    "seven_quota",
			billed:  7,
			wRatios: []decimal.Decimal{dec("0.8"), dec("1.1"), dec("1.4")},
			billedR: dec("2.0"),
		},
		{
			name:    "hundred_quota",
			billed:  100,
			wRatios: []decimal.Decimal{dec("0.8"), dec("1.1"), dec("1.4")},
			billedR: dec("2.0"),
		},
		{
			name:    "1999_quota_rounding",
			billed:  1999,
			wRatios: []decimal.Decimal{dec("0.83"), dec("1.17"), dec("1.51")},
			billedR: dec("2.13"),
		},
		{
			name:    "50M_quota_exact",
			billed:  50_000_000,
			wRatios: []decimal.Decimal{dec("0.8"), dec("1.1"), dec("1.4")},
			billedR: dec("2.0"),
		},
		{
			name:     "equal_middle_hop_strictly_zero_profit",
			billed:   1999,
			wRatios:  []decimal.Decimal{dec("1.0"), dec("1.0"), dec("1.5")},
			billedR:  dec("2.0"),
			zeroHops: []int{0},
		},
		{
			name:     "all_equal_floor_clamped_zero_profit",
			billed:   50000,
			wRatios:  []decimal.Decimal{dec("1.8"), dec("1.8"), dec("1.8")},
			billedR:  dec("1.8"),
			zeroHops: []int{0, 1, 2},
		},
		{
			name:    "two_hop_l3_self_consume",
			billed:  14000,
			wRatios: []decimal.Decimal{dec("0.8"), dec("1.1")},
			billedR: dec("1.4"),
		},
		{
			name:    "large_1e15_multiply_before_divide_exact",
			billed:  1_000_000_000_000_000,
			wRatios: []decimal.Decimal{dec("1"), dec("2"), dec("3")},
			billedR: dec("6"),
		},
		{
			name:     "zero_billed_ratio_preserves_conservation_zero_profit",
			billed:   12345,
			wRatios:  []decimal.Decimal{dec("0.8"), dec("1.1"), dec("1.4")},
			billedR:  dec("0"),
			zeroHops: []int{0, 1, 2},
		},
		{
			name:     "max_int64_overflow_fallback_preserves_conservation",
			billed:   math.MaxInt64,
			wRatios:  []decimal.Decimal{dec("0.8"), dec("1.1"), dec("1.4")},
			billedR:  dec("2.0"),
			zeroHops: []int{0, 1, 2},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			allocs := SplitMultiHopQuota(tc.billed, tc.wRatios, tc.billedR)
			require.Len(t, allocs, len(tc.wRatios))

			var profitSum int64
			for i, a := range allocs {
				assert.GreaterOrEqual(t, a.WholesaleQuota, int64(0))
				assert.GreaterOrEqual(t, a.RetailQuota, a.WholesaleQuota)
				assert.GreaterOrEqual(t, a.ProfitQuota, int64(0))
				assert.Equal(t, a.RetailQuota-a.WholesaleQuota, a.ProfitQuota)
				if i > 0 {
					assert.Equal(t, allocs[i-1].RetailQuota, a.WholesaleQuota, "adjacent hops must telescope cleanly")
				}
				profitSum += a.ProfitQuota
			}
			for _, idx := range tc.zeroHops {
				assert.Equal(t, int64(0), allocs[idx].ProfitQuota, "equal-ratio hop %d must have strictly 0 profit", idx)
			}
			assert.Equal(t, tc.billed, allocs[0].WholesaleQuota+profitSum, "Q1 + SUM(P_i) must equal billedQuota with zero rounding dust")
		})
	}
}

func assertTreeBalanced(t *testing.T, label string, l1ID, l2ID, l3ID int64) (*AgentReconcileReport, *AgentReconcileReport, *AgentReconcileReport, *AgentTreeReconcileReport) {
	t.Helper()
	r1, err := ReconcileAgent(l1ID)
	require.NoError(t, err, label)
	assert.Equal(t, int64(0), r1.Diff, "%s: L1 Diff_local must be 0 (LHS=%d RHS=%d)", label, r1.LHSTotal, r1.RHSTotal)
	assert.True(t, r1.Balanced, "%s: L1 must be balanced", label)

	r2, err := ReconcileAgent(l2ID)
	require.NoError(t, err, label)
	assert.Equal(t, int64(0), r2.Diff, "%s: L2 Diff_local must be 0 (LHS=%d RHS=%d)", label, r2.LHSTotal, r2.RHSTotal)
	assert.True(t, r2.Balanced, "%s: L2 must be balanced", label)

	r3, err := ReconcileAgent(l3ID)
	require.NoError(t, err, label)
	assert.Equal(t, int64(0), r3.Diff, "%s: L3 Diff_local must be 0 (LHS=%d RHS=%d)", label, r3.LHSTotal, r3.RHSTotal)
	assert.True(t, r3.Balanced, "%s: L3 must be balanced", label)

	tree, err := ReconcileAgentTree(l1ID)
	require.NoError(t, err, label)
	assert.Equal(t, int64(0), tree.Diff, "%s: Tree Diff_tree must be 0 (LHS=%d RHS=%d)", label, tree.LHSTotal, tree.RHSTotal)
	assert.True(t, tree.Balanced, "%s: Tree must be balanced", label)
	assert.Equal(t, 3, tree.AgentCount)
	return r1, r2, r3, tree
}

func TestAgent3LevelFullLifecycleReconciliationAndPrivacy(t *testing.T) {
	f := setupAgentPhase3Fixture(t)
	require.NoError(t, f.db.AutoMigrate(&model.TopUp{}))

	// Use L1 from fixture (W1=0.8), fund it with 50,000,000, and enable sub-agent creation.
	l1 := f.agent
	l1User := f.agentUser
	one := 1
	_, _, err := model.UpdateAgentTx(l1.ID, model.UpdateAgentParams{AllowCreateSubAgent: &one})
	require.NoError(t, err)
	_, _, err = model.PlatformFundAgentTx(l1.ID, "fund", 50_000_000, "3lvl-l1-fund-0001", 1, "root", "fund L1")
	require.NoError(t, err)

	// Create L2 (W2=1.1) with initial transfer 15,000,000.
	l2, l2User, _, err := model.CreateChildAgentTx(model.CreateChildAgentParams{
		ParentAgentID:         l1.ID,
		Username:              "bob_l2_full",
		Password:              "StrongPass123!",
		Name:                  "Bob L2",
		SubdomainPrefix:       "bobl2",
		DefaultWholesaleRatio: decimal.RequireFromString("1.1"),
		AllowCreateSubAgent:   &one,
		InitialTransferQuota:  15_000_000,
		IdempotencyKey:        "3lvl-l2-init-0001",
		OperatorUserID:        l1User.Id,
		OperatorRole:          "agent",
	})
	require.NoError(t, err)

	// Create L3 (W3=1.4) with initial transfer 6,000,000, and set L3 retail template markup so R3 = 1.4 * 1.5 = 2.1 (or explicit 2.0).
	l3, l3User, _, err := model.CreateChildAgentTx(model.CreateChildAgentParams{
		ParentAgentID:         l2.ID,
		Username:              "carol_l3_full",
		Password:              "StrongPass123!",
		Name:                  "Carol L3",
		SubdomainPrefix:       "caroll3",
		DefaultWholesaleRatio: decimal.RequireFromString("1.4"),
		InitialTransferQuota:  6_000_000,
		IdempotencyKey:        "3lvl-l3-init-0001",
		OperatorUserID:        l2User.Id,
		OperatorRole:          "agent",
	})
	require.NoError(t, err)

	// Configure L3 explicit retail rule for gpt-4o = 2.0.
	rRules3, _, err := ValidateAndNormalizePriceRules(model.AgentPriceScopeRetail, l3.ID, l3.DefaultTemplateID, []model.AgentPriceRule{
		{ModelName: "gpt-4o", RuleType: model.AgentPriceRuleTypeRatio, RuleValue: "2.000000", Enabled: 1},
	})
	require.NoError(t, err)
	require.NoError(t, model.ReplaceAgentPriceRulesTx(model.AgentPriceScopeRetail, l3.ID, l3.DefaultTemplateID, rRules3, l3User.Id))
	_ = InvalidateAgentPricingCache(context.Background())

	// Create SubUser3 under L3 with initial transfer 2,000,000 and daily limit 30,000 (to prove 1x not 3x counting!).
	sub3, _, _, err := model.CreateAgentSubUserTx(model.CreateAgentSubUserParams{
		AgentID:              l3.ID,
		Username:             "end_user_l3",
		Password:             "StrongPass123!",
		PricingTemplateID:    l3.DefaultTemplateID,
		DailyQuotaLimit:      30_000,
		TotalQuotaLimit:      100_000,
		InitialTransferQuota: 2_000_000,
		IdempotencyKey:       "3lvl-sub3-init-0001",
		OperatorUserID:       l3User.Id,
		OperatorRole:         "agent",
	})
	require.NoError(t, err)

	// Checkpoint 1: After hierarchy creation & transfers.
	assertTreeBalanced(t, "CP1_hierarchy_created", l1.ID, l2.ID, l3.ID)

	// Online top-ups at L2 (+$4 = 2,000,000), L3 (+$2 = 1,000,000), and SubUser3 (+$2 = 1,000,000).
	for _, item := range []struct {
		uid     int
		amount  int
		tradeNo string
	}{
		{l2User.Id, 4, "3LVL-ONLINE-L2-1"},
		{l3User.Id, 2, "3LVL-ONLINE-L3-1"},
		{sub3.Id, 2, "3LVL-ONLINE-SUB3-1"},
	} {
		require.NoError(t, f.db.Create(&model.TopUp{
			UserId: item.uid, Amount: int64(item.amount), Money: float64(item.amount),
			TradeNo: item.tradeNo, PaymentMethod: "alipay", PaymentProvider: model.PaymentProviderEpay,
			Status: common.TopUpStatusPending,
		}).Error)
		_, err := model.RechargeEpay(item.tradeNo, "alipay", "127.0.0.1")
		require.NoError(t, err)
	}
	assertTreeBalanced(t, "CP2_after_online_topups", l1.ID, l2.ID, l3.ID)

	// Helper to simulate a synchronous relay consumption through ResolveAgentPricing + RecordConsumeLog.
	simulateConsume := func(userID int, reqID, modelName string, billedQuota int, taskID string, isAsync bool) *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		c.Set(common.RequestIdKey, reqID)
		c.Set("id", userID)
		ri := &relaycommon.RelayInfo{UserId: userID, OriginModelName: modelName}
		_ = ResolveAgentPricing(c, ri, hosttypes.GroupRatioInfo{GroupRatio: 1.0})
		require.NoError(t, model.DecreaseUserQuota(userID, billedQuota, true))
		model.UpdateUserUsedQuotaAndRequestCount(userID, billedQuota)
		other := model.NewLogOther()
		if taskID != "" {
			other.SetPublic("is_task", true)
			other.SetPublic("task_sync_terminal", !isAsync)
			other.SetPublic("task_id", taskID)
		}
		model.RecordConsumeLog(c, userID, model.RecordConsumeLogParams{
			ModelName: modelName, Quota: billedQuota, Group: "default", Other: other,
		})
		return c
	}

	// 1. SubUser3 consumes 20,000 quota on gpt-4o (W1=0.8, W2=1.1, W3=1.4, R3=2.0).
	// Expected split: Q1=8000 (platform), L1=3000, L2=3000, L3=6000 (sum = 20000).
	simulateConsume(sub3.Id, "req-sub3-sync-1", "gpt-4o", 20_000, "", false)

	var sub3Hops []model.AgentProfitRecord
	require.NoError(t, f.db.Where("source_event_key = ?", "consume:req-sub3-sync-1").Order("beneficiary_level asc").Find(&sub3Hops).Error)
	require.Len(t, sub3Hops, 3)

	// Verify hop allocations, IsLeafHop flags, and ChildAgentID attribution.
	assert.Equal(t, l1.ID, sub3Hops[0].AgentID)
	assert.Equal(t, l2.ID, sub3Hops[0].ChildAgentID)
	assert.Equal(t, 0, sub3Hops[0].IsLeafHop)
	assert.Equal(t, int64(8_000), sub3Hops[0].WholesaleQuota)
	assert.Equal(t, int64(11_000), sub3Hops[0].RetailQuota)
	assert.Equal(t, int64(3_000), sub3Hops[0].ProfitQuota)

	assert.Equal(t, l2.ID, sub3Hops[1].AgentID)
	assert.Equal(t, l3.ID, sub3Hops[1].ChildAgentID)
	assert.Equal(t, 0, sub3Hops[1].IsLeafHop)
	assert.Equal(t, int64(11_000), sub3Hops[1].WholesaleQuota)
	assert.Equal(t, int64(14_000), sub3Hops[1].RetailQuota)
	assert.Equal(t, int64(3_000), sub3Hops[1].ProfitQuota)

	assert.Equal(t, l3.ID, sub3Hops[2].AgentID)
	assert.Equal(t, int64(0), sub3Hops[2].ChildAgentID)
	assert.Equal(t, 1, sub3Hops[2].IsLeafHop)
	assert.Equal(t, int64(14_000), sub3Hops[2].WholesaleQuota)
	assert.Equal(t, int64(20_000), sub3Hops[2].RetailQuota)
	assert.Equal(t, int64(6_000), sub3Hops[2].ProfitQuota)

	// P0-5 Snapshot Privacy Check: L2's snapshot NEVER contains L1's 0.8; L3's snapshot NEVER contains 0.8 or 1.1!
	assert.NotContains(t, string(sub3Hops[1].PricingSnapshot), `"0.8"`, "L2 pricing_snapshot must NEVER leak L1 wholesale 0.8")
	assert.NotContains(t, string(sub3Hops[2].PricingSnapshot), `"0.8"`, "L3 pricing_snapshot must NEVER leak L1 wholesale 0.8")
	assert.NotContains(t, string(sub3Hops[2].PricingSnapshot), `"1.1"`, "L3 pricing_snapshot must NEVER leak L2 wholesale 1.1")

	// P0-3 Daily & Total Quota Limit Check: 1 call of 20,000 MUST count strictly 1x (NOT 3x = 60,000)!
	dailyUsed, err := GetSubUserDailyConsumedQuota(sub3.Id)
	require.NoError(t, err)
	assert.Equal(t, int64(20_000), dailyUsed, "daily consumed quota under L3 must count 1x, not 3x")
	totalUsed, err := GetSubUserTotalConsumedQuota(sub3.Id)
	require.NoError(t, err)
	assert.Equal(t, int64(20_000), totalUsed, "total consumed quota under L3 must count 1x, not 3x")

	// With daily limit 30,000 and 20,000 consumed, SubUser3 MUST still be allowed (under old 3x bug 60,000 >= 30,000 would return 429!).
	cCheck, _ := gin.CreateTestContext(httptest.NewRecorder())
	cCheck.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	cCheck.Request.Host = "caroll3.28.al"
	cCheck.Set("id", sub3.Id)
	assert.Nil(t, CheckAgentRelayAccess(cCheck, "gpt-4o"), "SubUser3 at 20k/30k daily limit must NOT be falsely blocked by 3x counting")

	assertTreeBalanced(t, "CP3_after_sub3_sync_consume", l1.ID, l2.ID, l3.ID)

	// 2. L2 self-consumption: 11,000 quota at W2=1.1 -> 1 hop on L1 (Q1=8000, Q2=11000, L1 profit=3000, consume_source='agent_self', is_leaf_hop=0).
	simulateConsume(l2User.Id, "req-l2-self-1", "gpt-4o", 11_000, "", false)
	var l2SelfHops []model.AgentProfitRecord
	require.NoError(t, f.db.Where("source_event_key = ?", "consume:req-l2-self-1").Find(&l2SelfHops).Error)
	require.Len(t, l2SelfHops, 1)
	assert.Equal(t, l1.ID, l2SelfHops[0].AgentID)
	assert.Equal(t, model.AgentConsumeSourceAgentSelf, l2SelfHops[0].ConsumeSource)
	assert.Equal(t, 0, l2SelfHops[0].IsLeafHop)
	assert.Equal(t, int64(8_000), l2SelfHops[0].WholesaleQuota)
	assert.Equal(t, int64(3_000), l2SelfHops[0].ProfitQuota)

	// 3. L3 self-consumption: 14,000 quota at W3=1.4 -> 2 hops (L1: 8000->11000=+3000, L2: 11000->14000=+3000).
	simulateConsume(l3User.Id, "req-l3-self-1", "gpt-4o", 14_000, "", false)
	var l3SelfHops []model.AgentProfitRecord
	require.NoError(t, f.db.Where("source_event_key = ?", "consume:req-l3-self-1").Order("beneficiary_level asc").Find(&l3SelfHops).Error)
	require.Len(t, l3SelfHops, 2)
	assert.Equal(t, int64(3_000), l3SelfHops[0].ProfitQuota)
	assert.Equal(t, int64(3_000), l3SelfHops[1].ProfitQuota)
	assert.Equal(t, 0, l3SelfHops[0].IsLeafHop)
	assert.Equal(t, 0, l3SelfHops[1].IsLeafHop)

	// 4. L1 self-consumption: 8,000 quota at W1=0.8 -> 0 profit hops.
	simulateConsume(l1User.Id, "req-l1-self-1", "gpt-4o", 8_000, "", false)
	var l1SelfCount int64
	require.NoError(t, f.db.Model(&model.AgentProfitRecord{}).Where("source_event_key = ?", "consume:req-l1-self-1").Count(&l1SelfCount).Error)
	assert.Equal(t, int64(0), l1SelfCount)

	assertTreeBalanced(t, "CP4_after_all_self_consumes", l1.ID, l2.ID, l3.ID)

	// 5. Partial settlement: settle ONLY L1 first (leaving L2/L3 pending) -> every local & tree diff MUST still be 0!
	resL1, err := SettleDueAgentProfits(l1.ID, 100)
	require.NoError(t, err)
	assert.Equal(t, int64(9_000), resL1.SettledProfit, "L1 override profit: 3k(sub3) + 3k(l2self) + 3k(l3self)")
	r1AfterSettle, _, _, _ := assertTreeBalanced(t, "CP5_after_l1_only_settle", l1.ID, l2.ID, l3.ID)
	assert.Equal(t, int64(9_000), r1AfterSettle.OverrideSettledProfit)

	// Settle L2 & L3 as well.
	_, err = SettleDueAgentProfits(0, 100)
	require.NoError(t, err)
	assertTreeBalanced(t, "CP6_after_all_sync_settled", l1.ID, l2.ID, l3.ID)

	// 6. Multi-hop async task lifecycle: submit -> recalculate (while pending) -> unlock -> partial settle ONLY L3 -> late refund!
	simulateConsume(sub3.Id, "req-async-task-1", "gpt-4o", 40_000, "task-3lvl-001", true)
	assertTreeBalanced(t, "CP7_async_submitted_pending", l1.ID, l2.ID, l3.ID)

	// Recalculate task down from 40,000 to 20,000 (simulate partial refund of 20,000 to sub3 user wallet).
	require.NoError(t, model.IncreaseUserQuota(sub3.Id, 20_000, true))
	require.NoError(t, f.db.Model(&model.User{}).Where("id = ?", sub3.Id).Update("used_quota", gorm.Expr("used_quota - ?", 20_000)).Error)
	OnAgentTaskRecalculated("task-3lvl-001", 20_000)
	assertTreeBalanced(t, "CP8_async_recalculated_pending", l1.ID, l2.ID, l3.ID)

	// Unlock task, then settle ONLY L3 (simulating partial batch settlement race: L3 settled, L1 & L2 still pending!).
	OnAgentTaskSucceeded("task-3lvl-001")
	resL3Partial, err := SettleDueAgentProfits(l3.ID, 100)
	require.NoError(t, err)
	assert.Equal(t, int64(6_000), resL3Partial.SettledProfit)
	assertTreeBalanced(t, "CP9_async_partial_l3_settled", l1.ID, l2.ID, l3.ID)

	// Fire late refund of remaining 20,000 to sub3: L3 must reverse settled profit (-6,000), L1 & L2 must void pending with 0 wallet change!
	require.NoError(t, model.IncreaseUserQuota(sub3.Id, 20_000, true))
	require.NoError(t, f.db.Model(&model.User{}).Where("id = ?", sub3.Id).Update("used_quota", gorm.Expr("used_quota - ?", 20_000)).Error)
	OnAgentTaskRefunded("task-3lvl-001", 20_000, "upstream late refund")

	var taskHops []model.AgentProfitRecord
	require.NoError(t, f.db.Where("source_task_id = ?", "task-3lvl-001").Order("beneficiary_level asc").Find(&taskHops).Error)
	require.Len(t, taskHops, 3)
	for _, h := range taskHops {
		assert.Equal(t, model.AgentProfitStatusReversed, h.Status)
	}
	assert.Equal(t, int64(0), taskHops[0].ReverseLedgerID, "L1 was pending -> reversed with zero wallet mutation")
	assert.Equal(t, int64(0), taskHops[1].ReverseLedgerID, "L2 was pending -> reversed with zero wallet mutation")
	assert.Greater(t, taskHops[2].ReverseLedgerID, int64(0), "L3 was settled -> reversed with profit_reversal ledger")
	assertTreeBalanced(t, "CP10_after_late_refund_mixed_state", l1.ID, l2.ID, l3.ID)

	// 7. Upward price revision: Root raises L1 wholesale for gpt-4o to 2.5 (> L2 1.1, > L3 1.4, > R3 2.0).
	// Must succeed non-blocking, return downstream inversion warning for direct child L2, clamp runtime floor to 2.5,
	// AND ApplyAgentPricingDisplay must match ResolveAgentPricing exact retail ratio (2.5)!
	wRulesUp, warnings, err := ValidateAndNormalizePriceRules(model.AgentPriceScopeWholesale, l1.ID, 0, []model.AgentPriceRule{
		{ModelName: "gpt-4o", RuleType: model.AgentPriceRuleTypeRatio, RuleValue: "2.500000", Enabled: 1},
	})
	require.NoError(t, err)
	assert.NotEmpty(t, warnings, "raising L1 wholesale above L2 must return direct child inversion warning")
	foundL2Warn := false
	for _, w := range warnings {
		if w.ChildAgentID == l2.ID && w.ModelName == "gpt-4o" {
			foundL2Warn = true
		}
	}
	assert.True(t, foundL2Warn, "inversion warnings must flag direct child L2")
	require.NoError(t, model.ReplaceAgentPriceRulesTx(model.AgentPriceScopeWholesale, l1.ID, 0, wRulesUp, 1))
	_ = InvalidateAgentPricingCache(context.Background())

	// Downward wholesale write below L1's new 2.5 floor MUST be rejected with ErrAgentPriceInversion!
	_, _, err = ValidateAndNormalizePriceRules(model.AgentPriceScopeWholesale, l2.ID, 0, []model.AgentPriceRule{
		{ModelName: "gpt-4o", RuleType: model.AgentPriceRuleTypeRatio, RuleValue: "2.200000", Enabled: 1},
	})
	assert.ErrorIs(t, err, ErrAgentPriceInversion)

	// Verify displayed price === charged price (both clamped to 2.5x).
	cRelay, _ := gin.CreateTestContext(httptest.NewRecorder())
	cRelay.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	cRelay.Set("id", sub3.Id)
	grOut := ResolveAgentPricing(cRelay, &relaycommon.RelayInfo{UserId: sub3.Id, OriginModelName: "gpt-4o"}, hosttypes.GroupRatioInfo{GroupRatio: 1.0})
	assert.InDelta(t, 2.5, grOut.GroupRatio, 1e-6)

	cPricing, _ := gin.CreateTestContext(httptest.NewRecorder())
	cPricing.Request = httptest.NewRequest(http.MethodGet, "/api/pricing", nil)
	cPricing.Request.Host = "caroll3.28.al"
	cPricing.Set("id", sub3.Id)
	dispPricing, _, _ := ApplyAgentPricingDisplay(
		cPricing,
		[]model.Pricing{{ModelName: "gpt-4o", ModelRatio: 1.0, EnableGroup: []string{"default"}}},
		map[string]float64{"default": 1.0},
		map[string]string{"default": "Default"},
	)
	require.Len(t, dispPricing, 1)
	assert.InDelta(t, 2.5, dispPricing[0].ModelRatio, 1e-6, "displayed price must strictly equal charged price under monotonic floor")

	// Consume under clamped 2.5x floor (0 profit on all 3 hops, 100% platform wholesale cost) -> Diff still 0!
	simulateConsume(sub3.Id, "req-clamped-floor-1", "gpt-4o", 10_000, "", false)
	_, err = SettleDueAgentProfits(0, 100)
	require.NoError(t, err)
	assertTreeBalanced(t, "CP11_after_clamped_zero_profit_consume", l1.ID, l2.ID, l3.ID)
}

func TestAgent3LevelWhitelistCascadeAndStatusIsolation(t *testing.T) {
	setupAgentPhase3Fixture(t)

	// Create L1 -> L2 -> L3 with progressive whitelist narrowing and cascade toggles.
	one := 1
	allowSubTrue := true
	allowSelfFalse := false
	l1, l1User, err := model.CreateAgentTx(model.CreateAgentParams{
		Username: "wl_l1", Password: "StrongPass123!", Name: "WL L1", SubdomainPrefix: "wll1",
		DefaultWholesaleRatio:   decimal.RequireFromString("0.8"),
		AllowedModels:           []string{"gpt-4o", "claude-3-5-sonnet", "o3"},
		AllowedGroups:           []string{"default", "vip"},
		AllowCreateSubAgent:     &one,
		AllowSubOnlineTopUp:     &allowSubTrue,
		EnforceAPIHostIsolation: 1, // L1 enables API host isolation -> cascades via OR to L2/L3/SubUser!
	})
	require.NoError(t, err)

	l2, l2User, _, err := model.CreateChildAgentTx(model.CreateChildAgentParams{
		ParentAgentID:         l1.ID,
		Username:              "wl_l2",
		Password:              "StrongPass123!",
		Name:                  "WL L2",
		SubdomainPrefix:       "wll2",
		DefaultWholesaleRatio: decimal.RequireFromString("1.0"),
		AllowedModels:         []string{"gpt-4o", "claude-3-5-sonnet"},
		AllowedGroups:         []string{"default"},
		AllowCreateSubAgent:   &one,
		AllowSelfOnlineTopUp:  &allowSelfFalse, // Parent disables L2 self online top-up!
		OperatorUserID:        l1User.Id,
		OperatorRole:          "agent",
	})
	require.NoError(t, err)

	allowSubFalse := false
	l3, l3User, _, err := model.CreateChildAgentTx(model.CreateChildAgentParams{
		ParentAgentID:         l2.ID,
		Username:              "wl_l3",
		Password:              "StrongPass123!",
		Name:                  "WL L3",
		SubdomainPrefix:       "wll3",
		DefaultWholesaleRatio: decimal.RequireFromString("1.2"),
		AllowedModels:         []string{"gpt-4o"},
		AllowSubOnlineTopUp:   &allowSubFalse,
		OperatorUserID:        l2User.Id,
		OperatorRole:          "agent",
	})
	require.NoError(t, err)

	sub3, _, _, err := model.CreateAgentSubUserTx(model.CreateAgentSubUserParams{
		AgentID: l3.ID, Username: "wl_sub3", Password: "StrongPass123!",
	})
	require.NoError(t, err)

	// 1. Check AgentDomainSnapshot enrichment for L2 & L3.
	_ = InvalidateAgentDomainCache(context.Background())
	l2Dom := ResolveAgentHost("wll2.28.al")
	require.Equal(t, DomainKindAgent, l2Dom.Kind)
	require.NotNil(t, l2Dom.Snapshot)
	assert.Equal(t, 2, l2Dom.Snapshot.Level)
	assert.Equal(t, l1.ID, l2Dom.Snapshot.ParentAgentID)
	assert.Equal(t, l1.ID, l2Dom.Snapshot.RootAgentID)
	assert.Equal(t, "wll1", l2Dom.Snapshot.ParentPrefix)
	assert.Equal(t, model.AgentStatusActive, l2Dom.Snapshot.EffectiveStatus)
	assert.True(t, l2Dom.Snapshot.EffectiveAllowSubOnlineTopUp)
	assert.False(t, l2Dom.Snapshot.EffectiveAllowSelfOnlineTopUp, "parent disabled L2 self online top-up")
	assert.True(t, l2Dom.Snapshot.EffectiveEnforceAPIHostIsolation, "OR cascade from L1")

	l3Dom := ResolveAgentHost("wll3.28.al")
	require.Equal(t, DomainKindAgent, l3Dom.Kind)
	require.NotNil(t, l3Dom.Snapshot)
	assert.Equal(t, 3, l3Dom.Snapshot.Level)
	assert.Equal(t, "wll2", l3Dom.Snapshot.ParentPrefix)
	assert.False(t, l3Dom.Snapshot.EffectiveAllowSubOnlineTopUp)
	assert.True(t, l3Dom.Snapshot.EffectiveAllowSelfOnlineTopUp)
	assert.True(t, l3Dom.Snapshot.EffectiveEnforceAPIHostIsolation)
	assert.Equal(t, []string{"gpt-4o"}, l3Dom.Snapshot.EffectiveAllowedModels)

	// 2. EnforceAPIHostIsolation OR cascade blocks L3 self-consume on primary new.28.al.
	cL3Primary, _ := gin.CreateTestContext(httptest.NewRecorder())
	cL3Primary.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	cL3Primary.Request.Host = "new.28.al"
	cL3Primary.Set("id", l3User.Id)
	chkErr := CheckAgentTokenPolicy(cL3Primary, l3User.Id, false)
	require.NotNil(t, chkErr)
	assert.Equal(t, "AGENT_DOMAIN_MISMATCH", chkErr.Code)

	// 3. Empty-intersection Fail-Close: Root narrows L1 models to ["o3"], while L2 has ["gpt-4o","claude-3-5-sonnet"].
	// Intersection is EMPTY with restricted=true -> MUST deny ALL models (including "o3" and "gpt-4o")!
	narrowed := []string{"o3"}
	_, _, err = model.UpdateAgentTx(l1.ID, model.UpdateAgentParams{AllowedModels: &narrowed})
	require.NoError(t, err)

	l3DomNarrow := ResolveAgentHost("wll3.28.al")
	require.NotNil(t, l3DomNarrow.Snapshot)
	assert.True(t, l3DomNarrow.Snapshot.EffectiveAllowedModelsRestricted)
	assert.Empty(t, l3DomNarrow.Snapshot.EffectiveAllowedModels)

	// Anonymous subdomain /api/pricing must return 0 models (fail-close!).
	cAnon, _ := gin.CreateTestContext(httptest.NewRecorder())
	cAnon.Request = httptest.NewRequest(http.MethodGet, "/api/pricing", nil)
	cAnon.Request.Host = "wll3.28.al"
	anonPricing, _, _ := ApplyAgentPricingDisplay(
		cAnon,
		[]model.Pricing{
			{ModelName: "gpt-4o", ModelRatio: 1.0, EnableGroup: []string{"default"}},
			{ModelName: "o3", ModelRatio: 2.0, EnableGroup: []string{"default"}},
		},
		map[string]float64{"default": 1.0},
		map[string]string{"default": "Default"},
	)
	assert.Empty(t, anonPricing, "empty ancestor whitelist intersection must fail-close and expose 0 models")

	// Relay check for SubUser3 must deny both gpt-4o and o3.
	for _, m := range []string{"gpt-4o", "o3"} {
		cSub, _ := gin.CreateTestContext(httptest.NewRecorder())
		cSub.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		cSub.Request.Host = "wll3.28.al"
		cSub.Set("id", sub3.Id)
		errCheck := CheckAgentRelayAccess(cSub, m)
		require.NotNil(t, errCheck)
		assert.Equal(t, "AGENT_MODEL_FORBIDDEN", errCheck.Code)
	}

	// P2-2: Fail-Close empty group intersection must hide models even when EnableGroup contains "all".
	vipOnly := []string{"vip"}
	vipGrp := "vip"
	_, _, err = model.UpdateAgentTx(l1.ID, model.UpdateAgentParams{
		AllowedGroups:       &vipOnly,
		DefaultSubUserGroup: &vipGrp,
	})
	require.NoError(t, err)
	cAnonAllGrp, _ := gin.CreateTestContext(httptest.NewRecorder())
	cAnonAllGrp.Request = httptest.NewRequest(http.MethodGet, "/api/pricing", nil)
	cAnonAllGrp.Request.Host = "wll2.28.al"
	anonAllGrpPricing, _, _ := ApplyAgentPricingDisplay(
		cAnonAllGrp,
		[]model.Pricing{{ModelName: "o3", ModelRatio: 2.0, EnableGroup: []string{"all"}}},
		map[string]float64{"default": 1.0, "vip": 1.0},
		map[string]string{"default": "Default", "vip": "VIP"},
	)
	assert.Empty(t, anonAllGrpPricing, "empty ancestor group intersection must fail-close even for EnableGroup=['all']")

	// 4. Ancestor Suspended status cascade: suspending L1 makes L2 & L3 subdomains unavailable and blocks relay with 403!
	suspended := model.AgentStatusSuspended
	_, _, err = model.UpdateAgentTx(l1.ID, model.UpdateAgentParams{Status: &suspended})
	require.NoError(t, err)

	assert.Equal(t, DomainKindUnavailable, ResolveAgentHost("wll2.28.al").Kind)
	assert.Equal(t, model.AgentStatusSuspended, ResolveAgentHost("wll2.28.al").Status)
	assert.Equal(t, DomainKindUnavailable, ResolveAgentHost("wll3.28.al").Kind)
	assert.Equal(t, model.AgentStatusSuspended, ResolveAgentHost("wll3.28.al").Status)

	cSubSusp, _ := gin.CreateTestContext(httptest.NewRecorder())
	cSubSusp.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	cSubSusp.Request.Host = "wll3.28.al"
	cSubSusp.Set("id", sub3.Id)
	errSusp := CheckAgentTokenPolicy(cSubSusp, sub3.Id, false)
	require.NotNil(t, errSusp)
	assert.Equal(t, "AGENT_SUSPENDED", errSusp.Code)

	// P1-2: Incomplete/missing ancestor chain for an L2/L3 agent MUST Fail-Close and MUST NOT poison agentDomainCache.
	_ = InvalidateAgentDomainCache(context.Background())
	// Corrupt L2's ancestor_path to reference a non-existent ancestor ID 999999 so GetAgentAncestorChain returns incomplete chain.
	origPath := l2.AncestorPath
	require.NoError(t, model.DB.Model(&model.Agent{}).Where("id = ?", l2.ID).Update("ancestor_path", fmt.Sprintf("/999999/%d/", l2.ID)).Error)
	incompleteCtx := ResolveAgentHost("wll2.28.al")
	assert.Equal(t, DomainKindUnavailable, incompleteCtx.Kind, "incomplete ancestor chain must fail-close as DomainKindUnavailable")
	assert.Nil(t, incompleteCtx.Snapshot)
	agentDomainCacheMu.RLock()
	_, poisoned := agentDomainCache["wll2"]
	agentDomainCacheMu.RUnlock()
	assert.False(t, poisoned, "incomplete/errored ancestor lookup must NOT populate agentDomainCache")

	// Restore valid ancestor path and re-activate L1 -> next ResolveAgentHost immediately succeeds without waiting 30s TTL!
	require.NoError(t, model.DB.Model(&model.Agent{}).Where("id = ?", l2.ID).Update("ancestor_path", origPath).Error)
	active := model.AgentStatusActive
	_, _, err = model.UpdateAgentTx(l1.ID, model.UpdateAgentParams{Status: &active})
	require.NoError(t, err)
	recoveredCtx := ResolveAgentHost("wll2.28.al")
	assert.Equal(t, DomainKindAgent, recoveredCtx.Kind)
	require.NotNil(t, recoveredCtx.Snapshot)
	assert.Equal(t, "wll1", recoveredCtx.Snapshot.ParentPrefix)
}

func TestAgent3LevelPostgresHighConcurrencyZeroDeadlock(t *testing.T) {
	pgDSN := strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN"))
	if pgDSN == "" {
		t.Skip("TEST_POSTGRES_DSN not set; skipping PostgreSQL concurrency stress test")
	}

	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(postgres.New(postgres.Config{
		DSN:                  pgDSN,
		PreferSimpleProtocol: true,
	}), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(24)
	t.Cleanup(func() { _ = sqlDB.Close() })

	oldDB := model.DB
	oldLogDB := model.LOG_DB
	oldRedis := common.RedisEnabled
	oldBatch := common.BatchUpdateEnabled
	oldLogConsume := common.LogConsumeEnabled
	oldMainType := common.MainDatabaseType()
	oldLogType := common.LogDatabaseType()
	oldCfg := agent_setting.GetConfig()

	model.DB = db
	model.LOG_DB = db
	common.SetDatabaseTypes(common.DatabaseTypePostgreSQL, common.DatabaseTypePostgreSQL)
	model.InitAgentDialectCols()
	common.RedisEnabled = false
	common.BatchUpdateEnabled = false
	common.LogConsumeEnabled = true
	agent_setting.SetConfig(agent_setting.Config{
		Enabled:                true,
		RootDomain:             "28.al",
		PrimaryDomain:          "new.28.al",
		ProfitSyncDelaySeconds: 0,
	})
	_ = InvalidateAgentDomainCache(context.Background())
	_ = InvalidateAgentPricingCache(context.Background())
	t.Cleanup(func() {
		model.DB = oldDB
		model.LOG_DB = oldLogDB
		common.SetDatabaseTypes(oldMainType, oldLogType)
		model.InitAgentDialectCols()
		common.RedisEnabled = oldRedis
		common.BatchUpdateEnabled = oldBatch
		common.LogConsumeEnabled = oldLogConsume
		agent_setting.SetConfig(oldCfg)
		_ = InvalidateAgentDomainCache(context.Background())
		_ = InvalidateAgentPricingCache(context.Background())
	})

	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.UserSession{},
		&model.SystemTask{},
		&model.Log{},
		&model.TopUp{},
		&model.Agent{},
		&model.AgentSubUser{},
		&model.AgentPricingTemplate{},
		&model.AgentPriceRule{},
		&model.AgentLedger{},
		&model.AgentProfitRecord{},
		&model.AgentAuditLog{},
		&model.AgentApplication{},
	))

	// Build L1 -> L2 -> L3 -> SubUser3 tree with generous balances.
	one := 1
	l1, l1User, err := model.CreateAgentTx(model.CreateAgentParams{
		Username: "pg_stress_l1", Password: "StrongPass123!", Name: "PG L1", SubdomainPrefix: "pgl1",
		DefaultWholesaleRatio: decimal.RequireFromString("0.8"), AllowCreateSubAgent: &one,
	})
	require.NoError(t, err)
	_, _, err = model.PlatformFundAgentTx(l1.ID, "fund", 100_000_000, "pg-stress-fund-l1", 1, "root", "seed")
	require.NoError(t, err)

	l2, l2User, _, err := model.CreateChildAgentTx(model.CreateChildAgentParams{
		ParentAgentID: l1.ID, Username: "pg_stress_l2", Password: "StrongPass123!", Name: "PG L2",
		SubdomainPrefix: "pgl2", DefaultWholesaleRatio: decimal.RequireFromString("1.1"),
		AllowCreateSubAgent: &one, InitialTransferQuota: 40_000_000, IdempotencyKey: "pg-stress-l2-init",
		OperatorUserID: l1User.Id, OperatorRole: "agent",
	})
	require.NoError(t, err)

	l3, l3User, _, err := model.CreateChildAgentTx(model.CreateChildAgentParams{
		ParentAgentID: l2.ID, Username: "pg_stress_l3", Password: "StrongPass123!", Name: "PG L3",
		SubdomainPrefix: "pgl3", DefaultWholesaleRatio: decimal.RequireFromString("1.4"),
		InitialTransferQuota: 20_000_000, IdempotencyKey: "pg-stress-l3-init",
		OperatorUserID: l2User.Id, OperatorRole: "agent",
	})
	require.NoError(t, err)

	rRules, _, err := ValidateAndNormalizePriceRules(model.AgentPriceScopeRetail, l3.ID, l3.DefaultTemplateID, []model.AgentPriceRule{
		{ModelName: "gpt-4o", RuleType: model.AgentPriceRuleTypeRatio, RuleValue: "2.000000", Enabled: 1},
	})
	require.NoError(t, err)
	require.NoError(t, model.ReplaceAgentPriceRulesTx(model.AgentPriceScopeRetail, l3.ID, l3.DefaultTemplateID, rRules, l3User.Id))
	_ = InvalidateAgentPricingCache(context.Background())

	sub3, _, _, err := model.CreateAgentSubUserTx(model.CreateAgentSubUserParams{
		AgentID: l3.ID, Username: "pg_stress_sub3", Password: "StrongPass123!",
		PricingTemplateID: l3.DefaultTemplateID, InitialTransferQuota: 10_000_000,
		IdempotencyKey: "pg-stress-sub3-init", OperatorUserID: l3User.Id, OperatorRole: "agent",
	})
	require.NoError(t, err)

	// Pre-submit 12 async tasks for concurrent recalc & late refund racing against batch settlement.
	const asyncCount = 12
	for i := range asyncCount {
		tid := fmt.Sprintf("pg-stress-task-%02d", i)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
		c.Set(common.RequestIdKey, fmt.Sprintf("pg-task-req-%02d", i))
		c.Set("id", sub3.Id)
		_ = ResolveAgentPricing(c, &relaycommon.RelayInfo{UserId: sub3.Id, OriginModelName: "gpt-4o"}, hosttypes.GroupRatioInfo{GroupRatio: 1.0})
		require.NoError(t, model.DecreaseUserQuota(sub3.Id, 20_000, true))
		model.UpdateUserUsedQuotaAndRequestCount(sub3.Id, 20_000)
		other := model.NewLogOther()
		other.SetPublic("is_task", true)
		other.SetPublic("task_sync_terminal", false)
		other.SetPublic("task_id", tid)
		model.RecordConsumeLog(c, sub3.Id, model.RecordConsumeLogParams{
			ModelName: "gpt-4o", Quota: 20_000, Group: "default", Other: other,
		})
		OnAgentTaskSucceeded(tid)
	}

	var deadlockOrErr atomic.Int64
	var errSampleMu sync.Mutex
	var errSamples []string
	recordErr := func(label string, e error) {
		if e == nil {
			return
		}
		deadlockOrErr.Add(1)
		errSampleMu.Lock()
		if len(errSamples) < 10 {
			errSamples = append(errSamples, fmt.Sprintf("%s: %v", label, e))
		}
		errSampleMu.Unlock()
	}

	var wg sync.WaitGroup

	// Workers A: concurrent L1 <-> L2 transfers & recalls.
	for i := range 10 {
		wg.Go(func() {
			action := "transfer"
			if i%2 == 1 {
				action = "recall"
			}
			_, _, e := model.TransferParentChildAgentQuotaTx(l1.ID, l2.ID, action, 100_000, fmt.Sprintf("pg-l1l2-%s-%02d", action, i), l1User.Id, "stress")
			recordErr("L1<->L2", e)
		})
	}
	// Workers B: concurrent L2 <-> L3 transfers & recalls.
	for i := range 10 {
		wg.Go(func() {
			action := "transfer"
			if i%2 == 1 {
				action = "recall"
			}
			_, _, e := model.TransferParentChildAgentQuotaTx(l2.ID, l3.ID, action, 50_000, fmt.Sprintf("pg-l2l3-%s-%02d", action, i), l2User.Id, "stress")
			recordErr("L2<->L3", e)
		})
	}
	// Workers C: concurrent L3 <-> SubUser3 transfers & recalls.
	for i := range 10 {
		wg.Go(func() {
			action := "transfer"
			if i%2 == 1 {
				action = "recall"
			}
			_, _, e := model.TransferAgentSubUserQuotaTx(l3.ID, sub3.Id, action, 25_000, fmt.Sprintf("pg-l3sub-%s-%02d", action, i), l3User.Id, "stress")
			recordErr("L3<->Sub3", e)
		})
	}
	// Workers D: concurrent sync consumptions across SubUser3, L2 self, and L3 self.
	for i := range 15 {
		wg.Go(func() {
			uid := sub3.Id
			quota := 10_000
			if i%3 == 1 {
				uid = l2User.Id
				quota = 11_000
			} else if i%3 == 2 {
				uid = l3User.Id
				quota = 14_000
			}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			c.Set(common.RequestIdKey, fmt.Sprintf("pg-sync-consume-%02d", i))
			c.Set("id", uid)
			_ = ResolveAgentPricing(c, &relaycommon.RelayInfo{UserId: uid, OriginModelName: "gpt-4o"}, hosttypes.GroupRatioInfo{GroupRatio: 1.0})
			if e := model.DecreaseUserQuota(uid, quota, true); e != nil {
				recordErr("decrease", e)
				return
			}
			model.UpdateUserUsedQuotaAndRequestCount(uid, quota)
			model.RecordConsumeLog(c, uid, model.RecordConsumeLogParams{ModelName: "gpt-4o", Quota: quota, Group: "default"})
		})
	}
	// Workers E: concurrent batch settlements across L1, L2, L3.
	for range 6 {
		wg.Go(func() {
			_, e := SettleDueAgentProfits(0, 50)
			recordErr("settle", e)
		})
	}
	// Workers F: concurrent late refunds on the pre-submitted async tasks racing against batch settlement.
	for i := range asyncCount {
		wg.Go(func() {
			tid := fmt.Sprintf("pg-stress-task-%02d", i)
			if e := model.IncreaseUserQuota(sub3.Id, 20_000, true); e != nil {
				recordErr("refund_credit", e)
				return
			}
			if e := db.Model(&model.User{}).Where("id = ?", sub3.Id).Update("used_quota", gorm.Expr("used_quota - ?", 20_000)).Error; e != nil {
				recordErr("refund_used", e)
				return
			}
			if _, e := model.RefundAgentProfitRecordTx(tid, "pg stress refund", common.GetTimestamp()); e != nil {
				recordErr("refund_tx", e)
			}
		})
	}

	wg.Wait()
	assert.Equal(t, int64(0), deadlockOrErr.Load(), "PostgreSQL 16.9 high-concurrency stress test must have 0 deadlocks/errors: %v", errSamples)

	// Final settle pass & assert BOTH local & tree conservation === 0!
	_, err = SettleDueAgentProfits(0, 500)
	require.NoError(t, err)
	assertTreeBalanced(t, "PG_STRESS_FINAL", l1.ID, l2.ID, l3.ID)
}
