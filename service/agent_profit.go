package service

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const (
	agentConsumeSeqContextKey = "agent_consume_seq"
	agentTaskStatusContextKey = "agent_task_status"
	maxAgentSettleBatchesTick = 10
)

func init() {
	model.OnConsumeLogRecorded = OnConsumeSettled
}

// SetAgentTaskStatus records the exact task status on gin.Context right before
// RecordConsumeLog so OnConsumeSettled strictly distinguishes terminal SUCCESS
// from in-flight SUBMITTED/QUEUED/IN_PROGRESS or FAILURE (P0-6 & P0-7).
func SetAgentTaskStatus(c *gin.Context, status model.TaskStatus) {
	if c == nil || status == "" {
		return
	}
	c.Set(agentTaskStatusContextKey, status)
}

func getAgentTaskStatus(c *gin.Context) model.TaskStatus {
	if c == nil {
		return ""
	}
	if v, ok := c.Get(agentTaskStatusContextKey); ok {
		if st, ok := v.(model.TaskStatus); ok {
			return st
		}
	}
	return ""
}

// SplitMultiHopQuota computes exact telescoping integer allocations across
// 1..k hops from (billedQuota, wholesaleRatios=[B_1..B_k], billedRatio=D) using
// shopspring/decimal + common.WalletQuotaFromDecimalStrict.
//
// Invariants strictly guaranteed for every billedQuota >= 0 (including 1):
//   - 0 <= Q_1 <= Q_2 <= ... <= Q_k <= billedQuota
//   - P_i = Q_{i+1} - Q_i >= 0 for every hop i
//   - Equal adjacent ratios (B_i == B_{i-1}) yield strictly P_{i-1} == 0
//   - Q_1 + SUM(P_i) === billedQuota (ZERO 1-quota rounding dust)
func SplitMultiHopQuota(billedQuota int64, wholesaleRatios []decimal.Decimal, billedRatio decimal.Decimal) []model.MultiHopQuotaAllocation {
	k := len(wholesaleRatios)
	if k == 0 {
		return nil
	}
	allocs := make([]model.MultiHopQuotaAllocation, k)
	if billedQuota <= 0 {
		return allocs
	}
	if billedRatio.LessThanOrEqual(decimal.Zero) {
		for i := range k {
			allocs[i] = model.MultiHopQuotaAllocation{
				WholesaleQuota: billedQuota,
				RetailQuota:    billedQuota,
				ProfitQuota:    0,
			}
		}
		return allocs
	}

	boundaries := make([]int64, k+1)
	boundaries[k] = billedQuota

	for i := range k {
		var prev int64
		if i > 0 {
			prev = boundaries[i-1]
		}
		bi := wholesaleRatios[i]
		switch {
		case bi.GreaterThanOrEqual(billedRatio):
			boundaries[i] = billedQuota
		case i > 0 && bi.Equal(wholesaleRatios[i-1]):
			boundaries[i] = prev
		case bi.LessThanOrEqual(decimal.Zero):
			boundaries[i] = prev
		default:
			raw := decimal.NewFromInt(billedQuota).Mul(bi).DivRound(billedRatio, 6)
			w, err := common.WalletQuotaFromDecimalStrict(raw)
			if err != nil {
				common.SysError(common.LogText("agent multi-hop profit split overflow fallback: billed=%d hop=%d err=%v", billedQuota, i, err))
				boundaries[i] = billedQuota
			} else {
				boundaries[i] = min(max(int64(w), prev), billedQuota)
			}
		}
	}

	for i := range k {
		allocs[i] = model.MultiHopQuotaAllocation{
			WholesaleQuota: boundaries[i],
			RetailQuota:    boundaries[i+1],
			ProfitQuota:    boundaries[i+1] - boundaries[i],
		}
	}
	return allocs
}

// SplitRetailQuota splits a settled integer retailQuota into wholesaleQuota and
// profitQuota for a single hop via SplitMultiHopQuota.
func SplitRetailQuota(retailQuota int64, wholesaleFinal, retailFinal decimal.Decimal) (wholesaleQuota, profitQuota int64) {
	allocs := SplitMultiHopQuota(retailQuota, []decimal.Decimal{wholesaleFinal}, retailFinal)
	if len(allocs) == 0 {
		return 0, 0
	}
	return allocs[0].WholesaleQuota, allocs[0].ProfitQuota
}

// OnConsumeSettled captures every settled consumption for sub-users (1..3 hops)
// and L2/L3 self-consumption (1..2 hops) into agent_profit_records using
// telescoping integer boundaries and isolated per-hop pricing snapshots.
func OnConsumeSettled(c *gin.Context, userId int, params model.RecordConsumeLogParams, logId int64) {
	// Release any in-flight pre-consume daily/total quota reservation on settle.
	ReleaseAgentPreConsumeQuota(c)

	if !agent_setting.IsEnabled() || userId <= 0 || model.DB == nil {
		return
	}

	chainSnap := GetAgentPricingChainSnapshot(c)
	if chainSnap == nil || chainSnap.ConsumerUserID != userId {
		// Backward-compatible check if a test/caller manually attached a single-hop snapshot.
		if legacySnap := GetAgentPricingSnapshot(c); legacySnap != nil && legacySnap.SubUserID == userId {
			chainSnap = &AgentPricingChainSnapshot{
				ConsumerUserID:     userId,
				SourceAgentID:      legacySnap.AgentID,
				ConsumeSource:      model.AgentConsumeSourceSubUser,
				ModelName:          legacySnap.ModelName,
				UpstreamGroupRatio: legacySnap.UpstreamGroupRatio,
				BilledEffRatio:     legacySnap.RetailEffRatio,
				BilledFinalRatio:   legacySnap.RetailFinalRatio,
				Hops: []AgentPricingHopSnapshot{{
					AgentID:             legacySnap.AgentID,
					BeneficiaryLevel:    1,
					SourceAgentID:       legacySnap.AgentID,
					ChildAgentID:        0,
					SubUserID:           userId,
					ConsumeSource:       model.AgentConsumeSourceSubUser,
					IsLeafHop:           true,
					ModelName:           legacySnap.ModelName,
					TemplateID:          legacySnap.TemplateID,
					TemplateVersion:     legacySnap.TemplateVersion,
					UpstreamGroupRatio:  legacySnap.UpstreamGroupRatio,
					WholesaleEffRatio:   legacySnap.WholesaleEffRatio,
					RetailEffRatio:      legacySnap.RetailEffRatio,
					WholesaleFinalRatio: legacySnap.WholesaleFinalRatio,
					RetailFinalRatio:    legacySnap.RetailFinalRatio,
					WholesaleRuleID:     legacySnap.WholesaleRuleID,
					WholesaleRuleType:   legacySnap.WholesaleRuleType,
					RetailRuleID:        legacySnap.RetailRuleID,
					RetailRuleType:      legacySnap.RetailRuleType,
					FloorApplied:        legacySnap.FloorApplied,
				}},
			}
		} else {
			// P1-3: Never treat params.Other["group_ratio"] (which already contains billed final ratio)
			// as upstream G. Resolve true upstream group ratio from ratio_setting directly.
			relayCtx, err := ResolveAgentRelayContextForUser(userId)
			if err != nil || relayCtx == nil || relayCtx.Agent == nil {
				return
			}
			// L1 self-consumption has 0 profit hops (upstream is platform).
			if relayCtx.IsAgentSelf && relayCtx.Agent.EffectiveLevel() <= 1 {
				return
			}
			if !relayCtx.IsSubUser && !relayCtx.IsAgentSelf {
				return
			}
			upstreamG := resolveTrueUpstreamGroupRatio(userId, params.Group)
			common.SysError(common.LogText("agent OnConsumeSettled fallback pricing (missing snapshot): user=%d model=%s group=%s upstream_g=%.6f",
				userId, params.ModelName, params.Group, upstreamG))
			var tplID int64
			if relayCtx.IsSubUser && relayCtx.SubUser != nil {
				tplID = relayCtx.SubUser.PricingTemplateID
			}
			chain := relayCtx.AncestorChain
			if len(chain) == 0 {
				chain, err = model.GetAgentAncestorChain(model.DB, relayCtx.Agent.ID)
				if err != nil || len(chain) == 0 {
					return
				}
			}
			chainSnap, err = ResolveAgentPricingChain(chain, tplID, userId, params.ModelName, decimal.NewFromFloat(upstreamG), relayCtx.IsAgentSelf)
			if err != nil {
				common.SysError(common.LogText("agent OnConsumeSettled fallback pricing error: user=%d model=%s err=%v", userId, params.ModelName, err))
				return
			}
		}
	}
	if chainSnap == nil || len(chainSnap.Hops) == 0 {
		return
	}

	billedQuota := max(int64(params.Quota), 0)
	wholesaleRatios := make([]decimal.Decimal, len(chainSnap.Hops))
	for i, hop := range chainSnap.Hops {
		wholesaleRatios[i] = hop.WholesaleFinalRatio
	}
	allocs := SplitMultiHopQuota(billedQuota, wholesaleRatios, chainSnap.BilledFinalRatio)

	requestID := ""
	if c != nil {
		requestID = c.GetString(common.RequestIdKey)
	}
	taskStatus := getAgentTaskStatus(c)
	isTask, taskSyncTerminal, taskID := extractTaskMetadata(params, taskStatus)

	// P0-7: Never create pending profit for an immediately failed task.
	if isTask && taskStatus == model.TaskStatusFailure {
		return
	}

	// P0-7: Any task (including ProtocolOpenAIImage) is async/locked unless its
	// actual task status is already terminal SUCCESS.
	isAsync := isTask && !taskSyncTerminal && taskID != ""

	sourceEventKey := buildSourceEventKey(c, requestID, taskID)
	now := common.GetTimestamp()
	settleEligible := 1
	settleAfter := now + int64(agent_setting.ProfitSyncDelaySeconds())
	if isAsync {
		settleEligible = 0
		settleAfter = 0
	}

	var leafSubUserRetailDelta int64
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		for i, hop := range chainSnap.Hops {
			alloc := allocs[i]
			// P0-5: Marshal ONLY this hop's isolated snapshot so downstream hops
			// NEVER contain ancestor wholesale ratios.
			snapJSON := ""
			if b, mErr := common.Marshal(hop); mErr == nil {
				snapJSON = string(b)
			}
			rec := model.AgentProfitRecord{
				SourceEventKey:     sourceEventKey,
				SourceLogID:        logId,
				SourceRequestID:    requestID,
				SourceTaskID:       taskID,
				AgentID:            hop.AgentID,
				SourceAgentID:      hop.SourceAgentID,
				ChildAgentID:       hop.ChildAgentID,
				BeneficiaryLevel:   hop.BeneficiaryLevel,
				ConsumeSource:      hop.ConsumeSource,
				IsLeafHop:          boolToInt(hop.IsLeafHop),
				SubUserID:          userId,
				ModelName:          params.ModelName,
				IsAsyncTask:        boolToInt(isAsync),
				UpstreamGroupRatio: model.FormatDecimalString(hop.UpstreamGroupRatio),
				WholesaleRatio:     model.FormatDecimalString(hop.WholesaleFinalRatio),
				RetailRatio:        model.FormatDecimalString(hop.RetailFinalRatio),
				PricingSnapshot:    model.JSONText(snapJSON),
				RetailQuota:        alloc.RetailQuota,
				WholesaleQuota:     alloc.WholesaleQuota,
				ProfitQuota:        alloc.ProfitQuota,
				Status:             model.AgentProfitStatusPending,
				SettleEligible:     settleEligible,
				SettleAfter:        settleAfter,
				CreatedAt:          now,
				UpdatedAt:          now,
			}
			rowsAffected, insertErr := model.InsertAgentProfitRecordIdempotent(tx, &rec)
			if insertErr != nil {
				return insertErr
			}
			if rowsAffected > 0 && hop.IsLeafHop && hop.ConsumeSource == model.AgentConsumeSourceSubUser && alloc.RetailQuota > 0 {
				leafSubUserRetailDelta = alloc.RetailQuota
			}
		}
		return nil
	})
	if err != nil {
		common.SysError(common.LogText("failed to create agent_profit_record(s) (key=%s): %v", sourceEventKey, err))
		return
	}
	if leafSubUserRetailDelta > 0 {
		AdjustSubUserDailyConsumedQuota(userId, leafSubUserRetailDelta, now)
	}
}

func resolveTrueUpstreamGroupRatio(userID int, usingGroup string) float64 {
	userGroup, _ := model.GetUserGroup(userID, false)
	if usingGroup == "" {
		usingGroup = userGroup
	}
	if r, ok := ratio_setting.GetGroupGroupRatio(userGroup, usingGroup); ok {
		return r
	}
	return ratio_setting.GetGroupRatio(usingGroup)
}

func extractTaskMetadata(params model.RecordConsumeLogParams, taskStatus model.TaskStatus) (isTask bool, taskSyncTerminal bool, taskID string) {
	if params.Other != nil {
		if v, ok := params.Other.PublicValue("is_task"); ok {
			if b, ok := v.(bool); ok && b {
				isTask = true
			}
		}
		if v, ok := params.Other.PublicValue("task_sync_terminal"); ok {
			if b, ok := v.(bool); ok && b {
				taskSyncTerminal = true
			}
		}
		if v, ok := params.Other.PublicValue("task_id"); ok {
			if s, ok := v.(string); ok {
				taskID = strings.TrimSpace(s)
			}
		}
	}
	if taskStatus == model.TaskStatusSuccess {
		taskSyncTerminal = true
	}
	// Secondary fallback if an external caller only passed MJ params in Content.
	if taskID == "" {
		for _, msg := range params.Content {
			if msg == nil || msg.Params == nil {
				continue
			}
			idVal, hasID := msg.Params["id"].(string)
			actionVal, hasAction := msg.Params["action"].(string)
			if hasID && hasAction && strings.TrimSpace(idVal) != "" && strings.TrimSpace(actionVal) != "" {
				isTask = true
				taskID = strings.TrimSpace(idVal)
				break
			}
		}
	}
	return isTask, taskSyncTerminal, taskID
}

func buildSourceEventKey(c *gin.Context, requestID, taskID string) string {
	if taskID != "" {
		return "task_submit:" + taskID
	}
	if requestID == "" {
		return "consume:auto:" + common.GetUUID()
	}
	if c != nil {
		seq := c.GetInt(agentConsumeSeqContextKey) + 1
		c.Set(agentConsumeSeqContextKey, seq)
		if seq > 1 {
			return fmt.Sprintf("wss:%s:%d", requestID, seq)
		}
	}
	return "consume:" + requestID
}

// OnAgentTaskSucceeded unlocks an async task's pending profit record for batch settlement.
func OnAgentTaskSucceeded(taskID string) {
	if !agent_setting.IsEnabled() || strings.TrimSpace(taskID) == "" || model.DB == nil {
		return
	}
	now := common.GetTimestamp()
	if err := model.DB.Model(&model.AgentProfitRecord{}).
		Where("source_task_id = ? AND status = ?", taskID, model.AgentProfitStatusPending).
		Updates(map[string]any{
			"settle_eligible": 1,
			"settle_after":    now,
			"updated_at":      now,
		}).Error; err != nil {
		common.SysError(common.LogText("failed to unlock agent profit for task %s: %v", taskID, err))
	}
}

// OnAgentTaskRecalculated recomputes retail/wholesale/profit jointly across all
// 1..3 hops for a task whose actual settled quota changed, preserving the frozen
// per-hop ratios from submission time.
func OnAgentTaskRecalculated(taskID string, actualQuota int) {
	if !agent_setting.IsEnabled() || strings.TrimSpace(taskID) == "" || model.DB == nil {
		return
	}
	if actualQuota < 0 {
		actualQuota = 0
	}
	out, err := model.RecalculateAgentProfitRecordTx(taskID, int64(actualQuota), common.GetTimestamp(), SplitMultiHopQuota)
	if err != nil {
		common.SysError(common.LogText("failed to recalculate agent profit for task %s: %v", taskID, err))
		return
	}
	for _, wd := range out.WalletDeltas {
		if wd.Delta != 0 {
			model.SyncAgentUserQuotaCacheDelta(wd.AgentUserID, wd.Delta)
		}
	}
	if out.SubUserID > 0 && out.RetailDelta != 0 {
		AdjustSubUserDailyConsumedQuota(out.SubUserID, out.RetailDelta, out.RecordCreatedAt)
	}
}

// OnAgentTaskRefunded handles async task failure/refund across all 1..3 hops:
//   - If still 'pending': transitions directly to 'reversed' with ZERO wallet change.
//   - If already 'settled' (late refund): reverses profit from that agent's wallet + writes profit_reversal ledger.
func OnAgentTaskRefunded(taskID string, refundedQuota int, reason string) {
	if !agent_setting.IsEnabled() || strings.TrimSpace(taskID) == "" || model.DB == nil {
		return
	}
	out, err := model.RefundAgentProfitRecordTx(taskID, reason, common.GetTimestamp())
	if err != nil {
		common.SysError(common.LogText("failed to reverse agent profit for task %s: %v", taskID, err))
		return
	}
	for _, wd := range out.WalletDeltas {
		if wd.Delta != 0 {
			model.SyncAgentUserQuotaCacheDelta(wd.AgentUserID, wd.Delta)
		}
	}
	if out.SubUserID > 0 && out.RetailDelta != 0 {
		AdjustSubUserDailyConsumedQuota(out.SubUserID, out.RetailDelta, out.RecordCreatedAt)
	}
}

type AgentProfitSettleResult struct {
	SettledRecords int64 `json:"settled_records"`
	SettledProfit  int64 `json:"settled_profit"`
	AgentsSettled  int   `json:"agents_settled"`
}

// SettleDueAgentProfits batches eligible pending profit records into agent wallets.
// P1-6: uses leading index idx_apr_settle_due and drains up to 10 batches per
// agent per tick (5,000 records/tick) so high-throughput queues do not fall behind.
func SettleDueAgentProfits(filterAgentID int64, batchLimit int) (AgentProfitSettleResult, error) {
	var totalResult AgentProfitSettleResult
	if model.DB == nil {
		return totalResult, nil
	}
	if batchLimit <= 0 {
		batchLimit = 500
	}
	now := common.GetTimestamp()

	var agentIDs []int64
	if filterAgentID > 0 {
		agentIDs = []int64{filterAgentID}
	} else {
		if err := model.DB.Model(&model.AgentProfitRecord{}).
			Where("status = ? AND settle_eligible = 1 AND settle_after <= ?", model.AgentProfitStatusPending, now).
			Distinct().
			Pluck("agent_id", &agentIDs).Error; err != nil {
			return totalResult, err
		}
	}

	for _, agentID := range agentIDs {
		var agentRecords int64
		var agentProfit int64
		for range maxAgentSettleBatchesTick {
			cnt, profit, agentUserID, err := model.SettleSingleAgentProfitBatchTx(agentID, batchLimit, now)
			if err != nil {
				common.SysError(common.LogText("agent profit batch settle failed for agent %d: %v", agentID, err))
				if filterAgentID > 0 {
					return totalResult, err
				}
				break
			}
			if profit > 0 {
				model.SyncAgentUserQuotaCacheDelta(agentUserID, profit)
			}
			agentRecords += cnt
			agentProfit += profit
			if cnt < int64(batchLimit) {
				break
			}
		}
		if agentRecords > 0 {
			totalResult.SettledRecords += agentRecords
			totalResult.SettledProfit += agentProfit
			totalResult.AgentsSettled++
		}
	}
	return totalResult, nil
}

var startAgentSettlerOnce sync.Once

// StartAgentProfitSettler launches the periodic batch profit settler on master nodes.
func StartAgentProfitSettler() {
	if !common.IsMasterNode {
		return
	}
	startAgentSettlerOnce.Do(func() {
		go func() {
			interval := time.Duration(agent_setting.ProfitBatchIntervalSeconds()) * time.Second
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for range ticker.C {
				if !agent_setting.IsEnabled() {
					continue
				}
				if _, err := SettleDueAgentProfits(0, 500); err != nil {
					common.SysError(common.LogText("agent profit settler tick error: %v", err))
				}
			}
		}()
	})
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
