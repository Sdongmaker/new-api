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
	"gorm.io/gorm/clause"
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

// SplitRetailQuota splits a settled integer retailQuota into wholesaleQuota and
// profitQuota using shopspring/decimal + WalletQuotaFromDecimalStrict.
// Invariants guaranteed:
//   - 0 <= wholesaleQuota <= retailQuota
//   - profitQuota >= 0
//   - wholesaleQuota + profitQuota == retailQuota (exact zero-drift identity)
func SplitRetailQuota(retailQuota int64, wholesaleFinal, retailFinal decimal.Decimal) (wholesaleQuota, profitQuota int64) {
	if retailQuota <= 0 || retailFinal.LessThanOrEqual(decimal.Zero) {
		return 0, 0
	}
	if wholesaleFinal.GreaterThanOrEqual(retailFinal) {
		return retailQuota, 0
	}
	ratio := wholesaleFinal.DivRound(retailFinal, 12)
	rawWholesale := decimal.NewFromInt(retailQuota).Mul(ratio)
	w, err := common.WalletQuotaFromDecimalStrict(rawWholesale)
	if err != nil {
		common.SysError(common.LogText("agent profit split overflow fallback: retail=%d err=%v", retailQuota, err))
		return retailQuota, 0
	}
	w64 := min(max(int64(w), 0), retailQuota)
	return w64, retailQuota - w64
}

// OnConsumeSettled captures every settled sub-user consumption into
// agent_profit_records (always starting in 'pending' status).
func OnConsumeSettled(c *gin.Context, userId int, params model.RecordConsumeLogParams, logId int64) {
	// Release any in-flight pre-consume daily/total quota reservation on settle.
	ReleaseAgentPreConsumeQuota(c)

	if !agent_setting.IsEnabled() || userId <= 0 || model.DB == nil {
		return
	}

	snap := GetAgentPricingSnapshot(c)
	if snap == nil || snap.SubUserID != userId {
		// P1-3: Never treat params.Other["group_ratio"] (which already contains R_final)
		// as upstream G. Resolve true upstream group ratio from ratio_setting directly.
		relayCtx, err := ResolveAgentRelayContextForUser(userId)
		if err != nil || relayCtx == nil || !relayCtx.IsSubUser || relayCtx.Agent == nil || relayCtx.SubUser == nil {
			return
		}
		upstreamG := resolveTrueUpstreamGroupRatio(userId, params.Group)
		common.SysError(common.LogText("agent OnConsumeSettled fallback pricing (missing snapshot): user=%d model=%s group=%s upstream_g=%.6f",
			userId, params.ModelName, params.Group, upstreamG))
		snap, err = ComputeAgentModelPricing(relayCtx.Agent.ID, relayCtx.SubUser.PricingTemplateID, userId, params.ModelName, upstreamG)
		if err != nil {
			common.SysError(common.LogText("agent OnConsumeSettled fallback pricing error: user=%d model=%s err=%v", userId, params.ModelName, err))
			return
		}
	}

	retailQuota := int64(params.Quota)
	if retailQuota < 0 {
		retailQuota = 0
	}
	wholesaleQuota, profitQuota := SplitRetailQuota(retailQuota, snap.WholesaleFinalRatio, snap.RetailFinalRatio)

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

	snapJSON := ""
	if b, err := common.Marshal(snap); err == nil {
		snapJSON = string(b)
	}

	rec := model.AgentProfitRecord{
		SourceEventKey:     sourceEventKey,
		SourceLogID:        logId,
		SourceRequestID:    requestID,
		SourceTaskID:       taskID,
		AgentID:            snap.AgentID,
		SubUserID:          userId,
		ModelName:          params.ModelName,
		IsAsyncTask:        boolToInt(isAsync),
		UpstreamGroupRatio: model.FormatDecimalString(snap.UpstreamGroupRatio),
		WholesaleRatio:     model.FormatDecimalString(snap.WholesaleFinalRatio),
		RetailRatio:        model.FormatDecimalString(snap.RetailFinalRatio),
		PricingSnapshot:    model.JSONText(snapJSON),
		RetailQuota:        retailQuota,
		WholesaleQuota:     wholesaleQuota,
		ProfitQuota:        profitQuota,
		Status:             model.AgentProfitStatusPending,
		SettleEligible:     settleEligible,
		SettleAfter:        settleAfter,
		CreatedAt:          now,
		UpdatedAt:          now,
	}

	res := model.DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "source_event_key"}},
		DoNothing: true,
	}).Create(&rec)
	if res.Error != nil {
		common.SysError(common.LogText("failed to create agent_profit_record (key=%s): %v", sourceEventKey, res.Error))
		return
	}
	if res.RowsAffected > 0 && retailQuota > 0 {
		AdjustSubUserDailyConsumedQuota(userId, retailQuota, now)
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

// OnAgentTaskRecalculated recomputes retail/wholesale/profit for a task whose
// actual settled quota changed (partial refund or extra delta charge), preserving
// the frozen (wholesale_ratio, retail_ratio) from submission time.
func OnAgentTaskRecalculated(taskID string, actualQuota int) {
	if !agent_setting.IsEnabled() || strings.TrimSpace(taskID) == "" || model.DB == nil {
		return
	}
	if actualQuota < 0 {
		actualQuota = 0
	}
	out, err := model.RecalculateAgentProfitRecordTx(taskID, int64(actualQuota), common.GetTimestamp(), SplitRetailQuota)
	if err != nil {
		common.SysError(common.LogText("failed to recalculate agent profit for task %s: %v", taskID, err))
		return
	}
	if out.AgentWalletDelta != 0 {
		model.SyncAgentUserQuotaCacheDelta(out.AgentUserID, out.AgentWalletDelta)
	}
	if out.RetailDelta != 0 {
		AdjustSubUserDailyConsumedQuota(out.SubUserID, out.RetailDelta, out.RecordCreatedAt)
	}
}

// OnAgentTaskRefunded handles async task failure/refund:
//   - If still 'pending': transitions directly to 'reversed' with ZERO wallet change.
//   - If already 'settled' (late refund): reverses profit from agent wallet + writes profit_reversal ledger.
func OnAgentTaskRefunded(taskID string, refundedQuota int, reason string) {
	if !agent_setting.IsEnabled() || strings.TrimSpace(taskID) == "" || model.DB == nil {
		return
	}
	out, err := model.RefundAgentProfitRecordTx(taskID, reason, common.GetTimestamp())
	if err != nil {
		common.SysError(common.LogText("failed to reverse agent profit for task %s: %v", taskID, err))
		return
	}
	if out.AgentWalletDelta != 0 {
		model.SyncAgentUserQuotaCacheDelta(out.AgentUserID, out.AgentWalletDelta)
	}
	if out.RetailDelta != 0 {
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
