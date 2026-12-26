package service

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const agentConsumeSeqContextKey = "agent_consume_seq"

func init() {
	model.OnConsumeLogRecorded = OnConsumeSettled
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
	if !agent_setting.IsEnabled() || userId <= 0 || model.DB == nil {
		return
	}

	snap := GetAgentPricingSnapshot(c)
	if snap == nil || snap.SubUserID != userId {
		// Fallback resolution when HandleGroupRatio wasn't invoked on c (e.g. direct call).
		relayCtx, err := ResolveAgentRelayContextForUser(userId)
		if err != nil || relayCtx == nil || !relayCtx.IsSubUser || relayCtx.Agent == nil || relayCtx.SubUser == nil {
			return
		}
		upstreamG := 1.0
		if params.Other != nil {
			if gv, ok := params.Other.PublicValue("group_ratio"); ok {
				if gf, ok := toFloat64(gv); ok && gf >= 0 {
					upstreamG = gf
				}
			}
		}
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
	isTask, taskSync, taskID := extractTaskMetadata(params)
	isAsync := isTask && !taskSync && taskID != ""

	sourceEventKey := buildSourceEventKey(c, requestID, taskID)
	now := common.GetTimestamp()
	settleEligible := 1
	settleAfter := now + int64(agent_setting.ProfitSyncDelaySeconds())
	if isAsync {
		// Async task profits stay locked in pending until terminal SUCCESS.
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
		AdjustSubUserDailyConsumedQuota(userId, retailQuota)
	}
}

func extractTaskMetadata(params model.RecordConsumeLogParams) (isTask bool, taskSync bool, taskID string) {
	if params.Other != nil {
		if v, ok := params.Other.PublicValue("is_task"); ok {
			if b, ok := v.(bool); ok && b {
				isTask = true
			}
		}
		if v, ok := params.Other.PublicValue("task_sync"); ok {
			if b, ok := v.(bool); ok && b {
				taskSync = true
			}
		}
		if v, ok := params.Other.PublicValue("task_id"); ok {
			if s, ok := v.(string); ok {
				taskID = strings.TrimSpace(s)
			}
		}
	}
	// Detect Midjourney async submission (Content carries action + id params).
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
	return isTask, taskSync, taskID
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
	now := common.GetTimestamp()
	var agentUserID int
	var agentWalletDelta int64
	var subUserID int
	var retailDelta int64

	err := model.DB.Transaction(func(tx *gorm.DB) error {
		var probe model.AgentProfitRecord
		if err := tx.Where("source_task_id = ?", taskID).First(&probe).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}

		// Fixed lock order: agents -> users -> agent_profit_records
		var agent model.Agent
		if err := lockForUpdateTx(tx).Where("id = ?", probe.AgentID).First(&agent).Error; err != nil {
			return err
		}
		agentUserID = agent.UserID

		var agentUser model.User
		if err := lockForUpdateTx(tx).Where("id = ?", agent.UserID).First(&agentUser).Error; err != nil {
			return err
		}

		var rec model.AgentProfitRecord
		if err := lockForUpdateTx(tx).Where("id = ?", probe.ID).First(&rec).Error; err != nil {
			return err
		}
		if rec.Status == model.AgentProfitStatusReversed {
			return nil
		}

		wRatio, _ := rec.WholesaleRatio.Decimal()
		rRatio, _ := rec.RetailRatio.Decimal()
		newRetail := int64(actualQuota)
		newWholesale, newProfit := SplitRetailQuota(newRetail, wRatio, rRatio)
		oldRetail := rec.RetailQuota
		oldProfit := rec.ProfitQuota
		subUserID = rec.SubUserID
		retailDelta = newRetail - oldRetail

		if rec.Status == model.AgentProfitStatusPending {
			return tx.Model(&model.AgentProfitRecord{}).Where("id = ?", rec.ID).Updates(map[string]any{
				"retail_quota":    newRetail,
				"wholesale_quota": newWholesale,
				"profit_quota":    newProfit,
				"updated_at":      now,
			}).Error
		}

		// Rare settled task recalculation: adjust agent wallet by profitDelta.
		profitDelta := newProfit - oldProfit
		if profitDelta != 0 {
			before := int64(agentUser.Quota)
			after := before + profitDelta
			if err := tx.Model(&model.User{}).Where("id = ?", agentUser.Id).Update("quota", after).Error; err != nil {
				return err
			}
			ledgerType := model.AgentLedgerTypeProfitSettle
			amount := profitDelta
			if profitDelta < 0 {
				ledgerType = model.AgentLedgerTypeProfitReversal
				amount = -profitDelta
			}
			ledger := model.AgentLedger{
				IdempotencyKey:   fmt.Sprintf("profit_recalc:%d:%d", rec.ID, now),
				AgentID:          rec.AgentID,
				SubUserID:        rec.SubUserID,
				Type:             ledgerType,
				Amount:           amount,
				AgentQuotaBefore: before,
				AgentQuotaAfter:  after,
				OperatorUserID:   0,
				OperatorRole:     "system",
				RefID:            taskID,
				Remark:           "Async task recalculation profit adjustment",
				CreatedAt:        now,
			}
			if err := tx.Create(&ledger).Error; err != nil {
				return err
			}
			agentWalletDelta = profitDelta
		}
		return tx.Model(&model.AgentProfitRecord{}).Where("id = ?", rec.ID).Updates(map[string]any{
			"retail_quota":    newRetail,
			"wholesale_quota": newWholesale,
			"profit_quota":    newProfit,
			"updated_at":      now,
		}).Error
	})
	if err != nil {
		common.SysError(common.LogText("failed to recalculate agent profit for task %s: %v", taskID, err))
		return
	}
	if agentWalletDelta != 0 {
		model.SyncAgentUserQuotaCacheDelta(agentUserID, agentWalletDelta)
	}
	if retailDelta != 0 {
		AdjustSubUserDailyConsumedQuota(subUserID, retailDelta)
	}
}

// OnAgentTaskRefunded handles async task failure/refund:
//   - If still 'pending': transitions directly to 'reversed' with ZERO wallet change (anti-exploitation!).
//   - If already 'settled' (late refund): reverses profit from agent wallet + writes profit_reversal ledger.
func OnAgentTaskRefunded(taskID string, refundedQuota int, reason string) {
	if !agent_setting.IsEnabled() || strings.TrimSpace(taskID) == "" || model.DB == nil {
		return
	}
	now := common.GetTimestamp()
	var agentUserID int
	var agentWalletDelta int64
	var subUserID int
	var reversedRetail int64

	err := model.DB.Transaction(func(tx *gorm.DB) error {
		var probe model.AgentProfitRecord
		if err := tx.Where("source_task_id = ?", taskID).First(&probe).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}

		// Fixed lock order: agents -> users -> agent_profit_records
		var agent model.Agent
		if err := lockForUpdateTx(tx).Where("id = ?", probe.AgentID).First(&agent).Error; err != nil {
			return err
		}
		agentUserID = agent.UserID

		var agentUser model.User
		if err := lockForUpdateTx(tx).Where("id = ?", agent.UserID).First(&agentUser).Error; err != nil {
			return err
		}

		var rec model.AgentProfitRecord
		if err := lockForUpdateTx(tx).Where("id = ?", probe.ID).First(&rec).Error; err != nil {
			return err
		}
		if rec.Status == model.AgentProfitStatusReversed {
			return nil
		}

		subUserID = rec.SubUserID
		reversedRetail = rec.RetailQuota
		if len(reason) > 255 {
			reason = reason[:255]
		}

		if rec.Status == model.AgentProfitStatusPending {
			return tx.Model(&model.AgentProfitRecord{}).Where("id = ?", rec.ID).Updates(map[string]any{
				"status":          model.AgentProfitStatusReversed,
				"settle_eligible": 0,
				"reversed_at":     now,
				"reverse_reason":  reason,
				"updated_at":      now,
			}).Error
		}

		// Late refund on an already settled record: reverse profit from agent wallet.
		var revLedgerID int64
		if rec.ProfitQuota > 0 {
			before := int64(agentUser.Quota)
			after := before - rec.ProfitQuota
			if err := tx.Model(&model.User{}).Where("id = ?", agentUser.Id).Update("quota", after).Error; err != nil {
				return err
			}
			ledger := model.AgentLedger{
				IdempotencyKey:   fmt.Sprintf("profit_rev:%d", rec.ID),
				AgentID:          rec.AgentID,
				SubUserID:        rec.SubUserID,
				Type:             model.AgentLedgerTypeProfitReversal,
				Amount:           rec.ProfitQuota,
				AgentQuotaBefore: before,
				AgentQuotaAfter:  after,
				OperatorUserID:   0,
				OperatorRole:     "system",
				RefID:            taskID,
				Remark:           reason,
				CreatedAt:        now,
			}
			if err := tx.Create(&ledger).Error; err != nil {
				return err
			}
			revLedgerID = ledger.ID
			agentWalletDelta = -rec.ProfitQuota
		}
		return tx.Model(&model.AgentProfitRecord{}).Where("id = ?", rec.ID).Updates(map[string]any{
			"status":            model.AgentProfitStatusReversed,
			"settle_eligible":   0,
			"reversed_at":       now,
			"reverse_reason":    reason,
			"reverse_ledger_id": revLedgerID,
			"updated_at":        now,
		}).Error
	})
	if err != nil {
		common.SysError(common.LogText("failed to reverse agent profit for task %s: %v", taskID, err))
		return
	}
	if agentWalletDelta != 0 {
		model.SyncAgentUserQuotaCacheDelta(agentUserID, agentWalletDelta)
	}
	if reversedRetail > 0 {
		AdjustSubUserDailyConsumedQuota(subUserID, -reversedRetail)
	}
}

type AgentProfitSettleResult struct {
	SettledRecords int64 `json:"settled_records"`
	SettledProfit  int64 `json:"settled_profit"`
	AgentsSettled  int   `json:"agents_settled"`
}

// SettleDueAgentProfits batches eligible pending profit records into agent wallets.
// When filterAgentID > 0, only that agent is settled.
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
		cnt, profit, err := settleSingleAgentBatch(agentID, batchLimit, now)
		if err != nil {
			common.SysError(common.LogText("agent profit batch settle failed for agent %d: %v", agentID, err))
			if filterAgentID > 0 {
				return totalResult, err
			}
			continue
		}
		if cnt > 0 {
			totalResult.SettledRecords += cnt
			totalResult.SettledProfit += profit
			totalResult.AgentsSettled++
		}
	}
	return totalResult, nil
}

func settleSingleAgentBatch(agentID int64, batchLimit int, now int64) (int64, int64, error) {
	var settledCount int64
	var batchProfit int64
	var agentUserID int

	err := model.DB.Transaction(func(tx *gorm.DB) error {
		// Fixed lock order: 1. agents -> 2. users -> 3. agent_profit_records
		var agent model.Agent
		if err := lockForUpdateTx(tx).Where("id = ?", agentID).First(&agent).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return model.ErrAgentNotFound
			}
			return err
		}
		agentUserID = agent.UserID

		var agentUser model.User
		if err := lockForUpdateTx(tx).Where("id = ?", agent.UserID).First(&agentUser).Error; err != nil {
			return err
		}

		var pending []*model.AgentProfitRecord
		if err := lockForUpdateTx(tx).
			Where("agent_id = ? AND status = ? AND settle_eligible = 1 AND settle_after <= ?", agentID, model.AgentProfitStatusPending, now).
			Order("id asc").
			Limit(batchLimit).
			Find(&pending).Error; err != nil {
			return err
		}
		if len(pending) == 0 {
			return nil
		}

		ids := make([]int64, 0, len(pending))
		var sumProfit int64
		for _, rec := range pending {
			if rec.Status != model.AgentProfitStatusPending || rec.SettleEligible != 1 {
				continue
			}
			if rec.ProfitQuota < 0 {
				continue
			}
			if sumProfit > int64(common.MaxWalletQuota)-rec.ProfitQuota {
				return model.ErrWalletQuotaLimitExceeded
			}
			sumProfit += rec.ProfitQuota
			ids = append(ids, rec.ID)
		}
		if len(ids) == 0 {
			return nil
		}
		if err := common.ValidateWalletQuota(int(sumProfit)); err != nil {
			return err
		}

		before := int64(agentUser.Quota)
		if before > int64(common.MaxWalletQuota)-sumProfit {
			return model.ErrWalletQuotaLimitExceeded
		}
		after := before + sumProfit
		batchID := "pb-" + common.GetUUID()
		var ledgerID int64

		if sumProfit > 0 {
			if err := tx.Model(&model.User{}).Where("id = ?", agentUser.Id).Update("quota", after).Error; err != nil {
				return err
			}
			ledger := model.AgentLedger{
				IdempotencyKey:   "profit_batch:" + batchID,
				AgentID:          agentID,
				SubUserID:        0,
				Type:             model.AgentLedgerTypeProfitSettle,
				Amount:           sumProfit,
				AgentQuotaBefore: before,
				AgentQuotaAfter:  after,
				OperatorUserID:   0,
				OperatorRole:     "system",
				RefID:            batchID,
				Remark:           fmt.Sprintf("Settled %d profit records", len(ids)),
				CreatedAt:        now,
			}
			if err := tx.Create(&ledger).Error; err != nil {
				return err
			}
			ledgerID = ledger.ID
		}

		if err := tx.Model(&model.AgentProfitRecord{}).
			Where("id IN ?", ids).
			Updates(map[string]any{
				"status":              model.AgentProfitStatusSettled,
				"settled_at":          now,
				"settlement_batch_id": batchID,
				"ledger_id":           ledgerID,
				"updated_at":          now,
			}).Error; err != nil {
			return err
		}

		settledCount = int64(len(ids))
		batchProfit = sumProfit
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	if batchProfit > 0 {
		model.SyncAgentUserQuotaCacheDelta(agentUserID, batchProfit)
	}
	return settledCount, batchProfit, nil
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

func lockForUpdateTx(tx *gorm.DB) *gorm.DB {
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		return tx
	}
	return tx.Clauses(clause.Locking{Strength: "UPDATE"})
}

func toFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	default:
		return 0, false
	}
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
