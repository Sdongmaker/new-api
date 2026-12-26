package model

import (
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const (
	AgentProfitStatusPending  = "pending"
	AgentProfitStatusSettled  = "settled"
	AgentProfitStatusReversed = "reversed"
)

// OnConsumeLogRecorded is wired by service/agent_profit.go to capture every
// settled consumption for agent profit accounting, independent of LOG_DB or
// LogConsumeEnabled.
var OnConsumeLogRecorded func(c *gin.Context, userId int, params RecordConsumeLogParams, logId int64)

// PublicValue reads a public metadata entry from LogOther without mutating
// upstream log_other.go.
func (o *LogOther) PublicValue(key string) (any, bool) {
	if o == nil || o.public == nil {
		return nil, false
	}
	val, ok := o.public[key]
	return val, ok
}

type AgentProfitRecord struct {
	ID                 int64         `json:"id" gorm:"primaryKey"`
	SourceEventKey     string        `json:"source_event_key" gorm:"type:varchar(128);not null;uniqueIndex:uk_apr_source_event_key"`
	SourceLogID        int64         `json:"source_log_id" gorm:"type:bigint;not null;default:0;index:idx_apr_source_log_id"`
	SourceRequestID    string        `json:"source_request_id" gorm:"type:varchar(64);not null;default:'';index:idx_apr_request_id"`
	SourceTaskID       string        `json:"source_task_id" gorm:"type:varchar(191);not null;default:'';index:idx_apr_task_id"`
	AgentID            int64         `json:"agent_id" gorm:"not null;index:idx_apr_agent_status_settle,priority:1;index:idx_apr_agent_created,priority:1;index:idx_apr_settle_due,priority:4"`
	SubUserID          int           `json:"sub_user_id" gorm:"not null;index:idx_apr_sub_created,priority:1"`
	ModelName          string        `json:"model_name" gorm:"type:varchar(128);not null;index"`
	IsAsyncTask        int           `json:"is_async_task" gorm:"not null;default:0"`
	UpstreamGroupRatio DecimalString `json:"upstream_group_ratio" gorm:"type:decimal(18,6);not null;default:1.000000"`
	WholesaleRatio     DecimalString `json:"wholesale_ratio" gorm:"type:decimal(18,6);not null"`
	RetailRatio        DecimalString `json:"retail_ratio" gorm:"type:decimal(18,6);not null"`
	PricingSnapshot    JSONText      `json:"pricing_snapshot" gorm:"type:text"`
	RetailQuota        int64         `json:"retail_quota" gorm:"type:bigint;not null;default:0"`
	WholesaleQuota     int64         `json:"wholesale_quota" gorm:"type:bigint;not null;default:0"`
	ProfitQuota        int64         `json:"profit_quota" gorm:"type:bigint;not null;default:0"`
	Status             string        `json:"status" gorm:"type:varchar(16);not null;index:idx_apr_agent_status_settle,priority:2;index:idx_apr_settle_due,priority:1"`
	SettleEligible     int           `json:"settle_eligible" gorm:"not null;default:0;index:idx_apr_agent_status_settle,priority:3;index:idx_apr_settle_due,priority:2"`
	SettleAfter        int64         `json:"settle_after" gorm:"type:bigint;not null;default:0;index:idx_apr_agent_status_settle,priority:4;index:idx_apr_settle_due,priority:3"`
	SettledAt          int64         `json:"settled_at" gorm:"type:bigint;not null;default:0"`
	SettlementBatchID  string        `json:"settlement_batch_id" gorm:"type:varchar(64);not null;default:'';index"`
	LedgerID           int64         `json:"ledger_id" gorm:"type:bigint;not null;default:0"`
	ReversedAt         int64         `json:"reversed_at" gorm:"type:bigint;not null;default:0"`
	ReverseReason      string        `json:"reverse_reason" gorm:"type:varchar(255);not null;default:''"`
	ReverseLedgerID    int64         `json:"reverse_ledger_id" gorm:"type:bigint;not null;default:0"`
	CreatedAt          int64         `json:"created_at" gorm:"type:bigint;not null;index:idx_apr_agent_created,priority:2;index:idx_apr_sub_created,priority:2"`
	UpdatedAt          int64         `json:"updated_at" gorm:"type:bigint;not null"`
}

func (AgentProfitRecord) TableName() string {
	return "agent_profit_records"
}

type AgentProfitFilter struct {
	Status         string
	SubUserID      int
	ModelName      string
	StartTimestamp int64
	EndTimestamp   int64
}

func ListAgentProfitRecords(agentID int64, filter AgentProfitFilter, startIdx, num int) ([]*AgentProfitRecord, int64, error) {
	tx := DB.Model(&AgentProfitRecord{}).Where("agent_id = ?", agentID)
	if filter.Status != "" {
		tx = tx.Where("status = ?", filter.Status)
	}
	if filter.SubUserID > 0 {
		tx = tx.Where("sub_user_id = ?", filter.SubUserID)
	}
	if filter.ModelName != "" {
		tx = tx.Where("model_name = ?", filter.ModelName)
	}
	if filter.StartTimestamp > 0 {
		tx = tx.Where("created_at >= ?", filter.StartTimestamp)
	}
	if filter.EndTimestamp > 0 {
		tx = tx.Where("created_at <= ?", filter.EndTimestamp)
	}
	var total int64
	if err := tx.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []*AgentProfitRecord
	if err := tx.Order("id desc").Limit(num).Offset(startIdx).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

// AgentProfitMutationOutcome returns committed cache/counter deltas after a
// profit recalculation or refund transaction.
type AgentProfitMutationOutcome struct {
	AgentUserID      int
	AgentWalletDelta int64
	SubUserID        int
	RetailDelta      int64
	RecordCreatedAt  int64
}

// SplitRetailQuotaFn splits retailQuota by frozen (wholesaleFinal, retailFinal).
type SplitRetailQuotaFn func(retailQuota int64, wholesaleFinal, retailFinal decimal.Decimal) (wholesaleQuota, profitQuota int64)

// RecalculateAgentProfitRecordTx updates a task's profit record under the shared
// lockForUpdate(tx) helper in strict lock order: agents -> users -> agent_profit_records.
func RecalculateAgentProfitRecordTx(taskID string, actualQuota int64, now int64, splitFn SplitRetailQuotaFn) (AgentProfitMutationOutcome, error) {
	var out AgentProfitMutationOutcome
	err := DB.Transaction(func(tx *gorm.DB) error {
		var probe AgentProfitRecord
		if err := tx.Where("source_task_id = ?", taskID).First(&probe).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}

		// Fixed lock order: agents -> users -> agent_profit_records
		var agent Agent
		if err := lockForUpdate(tx).Where("id = ?", probe.AgentID).First(&agent).Error; err != nil {
			return err
		}
		out.AgentUserID = agent.UserID

		var agentUser User
		if err := lockForUpdate(tx).Unscoped().Where("id = ?", agent.UserID).First(&agentUser).Error; err != nil {
			return err
		}

		var rec AgentProfitRecord
		if err := lockForUpdate(tx).Where("id = ?", probe.ID).First(&rec).Error; err != nil {
			return err
		}
		if rec.Status == AgentProfitStatusReversed {
			return nil
		}

		wRatio, _ := rec.WholesaleRatio.Decimal()
		rRatio, _ := rec.RetailRatio.Decimal()
		newWholesale, newProfit := splitFn(actualQuota, wRatio, rRatio)
		oldRetail := rec.RetailQuota
		oldProfit := rec.ProfitQuota
		out.SubUserID = rec.SubUserID
		out.RetailDelta = actualQuota - oldRetail
		out.RecordCreatedAt = rec.CreatedAt

		if rec.Status == AgentProfitStatusPending {
			return tx.Model(&AgentProfitRecord{}).Where("id = ?", rec.ID).Updates(map[string]any{
				"retail_quota":    actualQuota,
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
			if err := tx.Model(&User{}).Unscoped().Where("id = ?", agentUser.Id).Update("quota", after).Error; err != nil {
				return err
			}
			ledgerType := AgentLedgerTypeProfitSettle
			amount := profitDelta
			if profitDelta < 0 {
				ledgerType = AgentLedgerTypeProfitReversal
				amount = -profitDelta
			}
			ledger := AgentLedger{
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
			out.AgentWalletDelta = profitDelta
		}
		return tx.Model(&AgentProfitRecord{}).Where("id = ?", rec.ID).Updates(map[string]any{
			"retail_quota":    actualQuota,
			"wholesale_quota": newWholesale,
			"profit_quota":    newProfit,
			"updated_at":      now,
		}).Error
	})
	return out, err
}

// RefundAgentProfitRecordTx voids a pending profit record (zero wallet mutation)
// or reverses a late-refunded settled profit record under lockForUpdate(tx).
func RefundAgentProfitRecordTx(taskID string, reason string, now int64) (AgentProfitMutationOutcome, error) {
	var out AgentProfitMutationOutcome
	err := DB.Transaction(func(tx *gorm.DB) error {
		var probe AgentProfitRecord
		if err := tx.Where("source_task_id = ?", taskID).First(&probe).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}

		// Fixed lock order: agents -> users -> agent_profit_records
		var agent Agent
		if err := lockForUpdate(tx).Where("id = ?", probe.AgentID).First(&agent).Error; err != nil {
			return err
		}
		out.AgentUserID = agent.UserID

		var agentUser User
		if err := lockForUpdate(tx).Unscoped().Where("id = ?", agent.UserID).First(&agentUser).Error; err != nil {
			return err
		}

		var rec AgentProfitRecord
		if err := lockForUpdate(tx).Where("id = ?", probe.ID).First(&rec).Error; err != nil {
			return err
		}
		if rec.Status == AgentProfitStatusReversed {
			return nil
		}

		out.SubUserID = rec.SubUserID
		out.RetailDelta = -rec.RetailQuota
		out.RecordCreatedAt = rec.CreatedAt
		if len(reason) > 255 {
			reason = reason[:255]
		}

		if rec.Status == AgentProfitStatusPending {
			return tx.Model(&AgentProfitRecord{}).Where("id = ?", rec.ID).Updates(map[string]any{
				"status":          AgentProfitStatusReversed,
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
			if err := tx.Model(&User{}).Unscoped().Where("id = ?", agentUser.Id).Update("quota", after).Error; err != nil {
				return err
			}
			ledger := AgentLedger{
				IdempotencyKey:   fmt.Sprintf("profit_rev:%d", rec.ID),
				AgentID:          rec.AgentID,
				SubUserID:        rec.SubUserID,
				Type:             AgentLedgerTypeProfitReversal,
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
			out.AgentWalletDelta = -rec.ProfitQuota
		}
		return tx.Model(&AgentProfitRecord{}).Where("id = ?", rec.ID).Updates(map[string]any{
			"status":            AgentProfitStatusReversed,
			"settle_eligible":   0,
			"reversed_at":       now,
			"reverse_reason":    reason,
			"reverse_ledger_id": revLedgerID,
			"updated_at":        now,
		}).Error
	})
	return out, err
}

// SettleSingleAgentProfitBatchTx settles up to batchLimit due pending profit
// records for one agent in a single atomic transaction using shared lockForUpdate(tx).
func SettleSingleAgentProfitBatchTx(agentID int64, batchLimit int, now int64) (settledCount int64, batchProfit int64, agentUserID int, err error) {
	err = DB.Transaction(func(tx *gorm.DB) error {
		// Fixed lock order: 1. agents -> 2. users -> 3. agent_profit_records
		var agent Agent
		if err := lockForUpdate(tx).Where("id = ?", agentID).First(&agent).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAgentNotFound
			}
			return err
		}
		agentUserID = agent.UserID

		var agentUser User
		if err := lockForUpdate(tx).Unscoped().Where("id = ?", agent.UserID).First(&agentUser).Error; err != nil {
			return err
		}

		var pending []*AgentProfitRecord
		if err := lockForUpdate(tx).
			Where("agent_id = ? AND status = ? AND settle_eligible = 1 AND settle_after <= ?", agentID, AgentProfitStatusPending, now).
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
			if rec.Status != AgentProfitStatusPending || rec.SettleEligible != 1 {
				continue
			}
			if rec.ProfitQuota < 0 {
				continue
			}
			if sumProfit > int64(common.MaxWalletQuota)-rec.ProfitQuota {
				return ErrWalletQuotaLimitExceeded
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
			return ErrWalletQuotaLimitExceeded
		}
		after := before + sumProfit
		batchID := "pb-" + common.GetUUID()
		var ledgerID int64

		if sumProfit > 0 {
			if err := tx.Model(&User{}).Unscoped().Where("id = ?", agentUser.Id).Update("quota", after).Error; err != nil {
				return err
			}
			ledger := AgentLedger{
				IdempotencyKey:   "profit_batch:" + batchID,
				AgentID:          agentID,
				SubUserID:        0,
				Type:             AgentLedgerTypeProfitSettle,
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

		if err := tx.Model(&AgentProfitRecord{}).
			Where("id IN ?", ids).
			Updates(map[string]any{
				"status":              AgentProfitStatusSettled,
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
	return settledCount, batchProfit, agentUserID, err
}
