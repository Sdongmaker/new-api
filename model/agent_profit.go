package model

import (
	"errors"
	"fmt"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	AgentProfitStatusPending  = "pending"
	AgentProfitStatusSettled  = "settled"
	AgentProfitStatusReversed = "reversed"

	AgentConsumeSourceSubUser   = "sub_user"
	AgentConsumeSourceAgentSelf = "agent_self"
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
	SourceEventKey     string        `json:"source_event_key" gorm:"type:varchar(128);not null;uniqueIndex:uk_apr_event_agent,priority:1;index:idx_apr_source_event_key"`
	SourceLogID        int64         `json:"source_log_id" gorm:"type:bigint;not null;default:0;index:idx_apr_source_log_id"`
	SourceRequestID    string        `json:"source_request_id" gorm:"type:varchar(64);not null;default:'';index:idx_apr_request_id"`
	SourceTaskID       string        `json:"source_task_id" gorm:"type:varchar(191);not null;default:'';index:idx_apr_task_id"`
	AgentID            int64         `json:"agent_id" gorm:"not null;uniqueIndex:uk_apr_event_agent,priority:2;index:idx_apr_agent_status_settle,priority:1;index:idx_apr_agent_created,priority:1;index:idx_apr_settle_due,priority:4"`
	SourceAgentID      int64         `json:"source_agent_id" gorm:"type:bigint;not null;default:0;index:idx_apr_source_agent"`
	ChildAgentID       int64         `json:"child_agent_id" gorm:"type:bigint;not null;default:0;index:idx_apr_child_agent"`
	BeneficiaryLevel   int           `json:"beneficiary_level" gorm:"type:int;not null;default:1"`
	ConsumeSource      string        `json:"consume_source" gorm:"type:varchar(16);not null;default:'sub_user'"`
	IsLeafHop          int           `json:"is_leaf_hop" gorm:"type:int;not null;default:1;index:idx_apr_sub_leaf_created,priority:2"`
	SubUserID          int           `json:"sub_user_id" gorm:"not null;index:idx_apr_sub_created,priority:1;index:idx_apr_sub_leaf_created,priority:1"`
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
	CreatedAt          int64         `json:"created_at" gorm:"type:bigint;not null;index:idx_apr_agent_created,priority:2;index:idx_apr_sub_created,priority:2;index:idx_apr_sub_leaf_created,priority:3"`
	UpdatedAt          int64         `json:"updated_at" gorm:"type:bigint;not null"`
}

func (AgentProfitRecord) TableName() string {
	return "agent_profit_records"
}

// InsertAgentProfitRecordIdempotent inserts one hop record using explicit column
// values (via map) so zero-valued fields on default:1 columns (notably
// is_leaf_hop=0 for override hops) are written verbatim across SQLite, MySQL,
// and PostgreSQL, with ON CONFLICT (source_event_key, agent_id) DO NOTHING.
func InsertAgentProfitRecordIdempotent(tx *gorm.DB, rec *AgentProfitRecord) (int64, error) {
	if rec == nil {
		return 0, nil
	}
	db := tx
	if db == nil {
		db = DB
	}
	consumeSource := rec.ConsumeSource
	if consumeSource == "" {
		consumeSource = AgentConsumeSourceSubUser
	}
	beneficiaryLevel := rec.BeneficiaryLevel
	if beneficiaryLevel <= 0 {
		beneficiaryLevel = 1
	}
	values := map[string]any{
		"source_event_key":     rec.SourceEventKey,
		"source_log_id":        rec.SourceLogID,
		"source_request_id":    rec.SourceRequestID,
		"source_task_id":       rec.SourceTaskID,
		"agent_id":             rec.AgentID,
		"source_agent_id":      rec.SourceAgentID,
		"child_agent_id":       rec.ChildAgentID,
		"beneficiary_level":    beneficiaryLevel,
		"consume_source":       consumeSource,
		"is_leaf_hop":          rec.IsLeafHop,
		"sub_user_id":          rec.SubUserID,
		"model_name":           rec.ModelName,
		"is_async_task":        rec.IsAsyncTask,
		"upstream_group_ratio": rec.UpstreamGroupRatio,
		"wholesale_ratio":      rec.WholesaleRatio,
		"retail_ratio":         rec.RetailRatio,
		"pricing_snapshot":     rec.PricingSnapshot,
		"retail_quota":         rec.RetailQuota,
		"wholesale_quota":      rec.WholesaleQuota,
		"profit_quota":         rec.ProfitQuota,
		"status":               rec.Status,
		"settle_eligible":      rec.SettleEligible,
		"settle_after":         rec.SettleAfter,
		"settled_at":           rec.SettledAt,
		"settlement_batch_id":  rec.SettlementBatchID,
		"ledger_id":            rec.LedgerID,
		"reversed_at":          rec.ReversedAt,
		"reverse_reason":       rec.ReverseReason,
		"reverse_ledger_id":    rec.ReverseLedgerID,
		"created_at":           rec.CreatedAt,
		"updated_at":           rec.UpdatedAt,
	}
	res := db.Model(&AgentProfitRecord{}).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "source_event_key"}, {Name: "agent_id"}},
		DoNothing: true,
	}).Create(values)
	return res.RowsAffected, res.Error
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
		tx = tx.Where("is_leaf_hop = 1 AND sub_user_id = ?", filter.SubUserID)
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

// AgentWalletDelta tracks a committed wallet quota change for one agent user.
type AgentWalletDelta struct {
	AgentID     int64
	AgentUserID int
	Delta       int64
}

// AgentProfitMutationOutcome returns committed cache/counter deltas after a
// multi-hop profit recalculation or refund transaction.
type AgentProfitMutationOutcome struct {
	AgentUserID      int
	AgentWalletDelta int64
	WalletDeltas     []AgentWalletDelta
	SubUserID        int
	RetailDelta      int64
	RecordCreatedAt  int64
}

// MultiHopQuotaAllocation holds one hop's exact telescoping integer split.
type MultiHopQuotaAllocation struct {
	WholesaleQuota int64
	RetailQuota    int64
	ProfitQuota    int64
}

// SplitMultiHopQuotaFn jointly computes telescoping integer allocations across
// 1..3 ordered hops from (billedQuota, wholesaleRatios, billedRatio).
type SplitMultiHopQuotaFn func(billedQuota int64, wholesaleRatios []decimal.Decimal, billedRatio decimal.Decimal) []MultiHopQuotaAllocation

// RecalculateAgentProfitRecordTx atomically updates ALL profit hop records for
// taskID under lockForUpdate(tx) in strict global lock order:
// agents(id ASC) -> users(id ASC) -> agent_profit_records(id ASC).
func RecalculateAgentProfitRecordTx(taskID string, actualQuota int64, now int64, splitMultiFn SplitMultiHopQuotaFn) (AgentProfitMutationOutcome, error) {
	var out AgentProfitMutationOutcome
	err := DB.Transaction(func(tx *gorm.DB) error {
		var probes []AgentProfitRecord
		if err := tx.Where("source_task_id = ?", taskID).Order("beneficiary_level asc, id asc").Find(&probes).Error; err != nil {
			return err
		}
		if len(probes) == 0 {
			return nil
		}

		agentIDs := make([]int64, 0, len(probes))
		recIDs := make([]int64, 0, len(probes))
		for i := range probes {
			agentIDs = append(agentIDs, probes[i].AgentID)
			recIDs = append(recIDs, probes[i].ID)
		}
		slices.Sort(agentIDs)
		agentIDs = slices.Compact(agentIDs)
		slices.Sort(recIDs)
		recIDs = slices.Compact(recIDs)

		// Fixed global lock order: 1. agents(id ASC)
		var lockedAgents []Agent
		if err := lockForUpdate(tx).Where("id IN ?", agentIDs).Order("id asc").Find(&lockedAgents).Error; err != nil {
			return err
		}
		agentByID := make(map[int64]*Agent, len(lockedAgents))
		userIDs := make([]int, 0, len(lockedAgents))
		for i := range lockedAgents {
			agentByID[lockedAgents[i].ID] = &lockedAgents[i]
			userIDs = append(userIDs, lockedAgents[i].UserID)
		}
		slices.Sort(userIDs)
		userIDs = slices.Compact(userIDs)

		// 2. users(id ASC)
		var lockedUsers []User
		if err := lockForUpdate(tx).Unscoped().Where("id IN ?", userIDs).Order("id asc").Find(&lockedUsers).Error; err != nil {
			return err
		}
		userByID := make(map[int]*User, len(lockedUsers))
		for i := range lockedUsers {
			userByID[lockedUsers[i].Id] = &lockedUsers[i]
		}

		// 3. agent_profit_records(id ASC)
		var lockedRecs []AgentProfitRecord
		if err := lockForUpdate(tx).Where("id IN ?", recIDs).Order("id asc").Find(&lockedRecs).Error; err != nil {
			return err
		}

		activeRecs := make([]*AgentProfitRecord, 0, len(lockedRecs))
		for i := range lockedRecs {
			if lockedRecs[i].Status != AgentProfitStatusReversed {
				activeRecs = append(activeRecs, &lockedRecs[i])
			}
		}
		if len(activeRecs) == 0 {
			return nil
		}
		// Sort top-down by beneficiary_level ASC, id ASC so telescoping boundaries align [L1, L2, L3].
		slices.SortFunc(activeRecs, func(a, b *AgentProfitRecord) int {
			if a.BeneficiaryLevel != b.BeneficiaryLevel {
				return a.BeneficiaryLevel - b.BeneficiaryLevel
			}
			if a.ID < b.ID {
				return -1
			}
			if a.ID > b.ID {
				return 1
			}
			return 0
		})

		wholesaleRatios := make([]decimal.Decimal, len(activeRecs))
		for i, rec := range activeRecs {
			wRatio, _ := rec.WholesaleRatio.Decimal()
			wholesaleRatios[i] = wRatio
		}
		billedRatio, _ := activeRecs[len(activeRecs)-1].RetailRatio.Decimal()
		allocs := splitMultiFn(actualQuota, wholesaleRatios, billedRatio)
		if len(allocs) != len(activeRecs) {
			return fmt.Errorf("multi-hop split length mismatch: got %d want %d", len(allocs), len(activeRecs))
		}

		for i, rec := range activeRecs {
			alloc := allocs[i]
			if rec.IsLeafHop == 1 && rec.ConsumeSource == AgentConsumeSourceSubUser {
				out.SubUserID = rec.SubUserID
				out.RetailDelta = alloc.RetailQuota - rec.RetailQuota
				out.RecordCreatedAt = rec.CreatedAt
			}

			if rec.Status == AgentProfitStatusPending {
				if err := tx.Model(&AgentProfitRecord{}).Where("id = ?", rec.ID).Updates(map[string]any{
					"retail_quota":    alloc.RetailQuota,
					"wholesale_quota": alloc.WholesaleQuota,
					"profit_quota":    alloc.ProfitQuota,
					"updated_at":      now,
				}).Error; err != nil {
					return err
				}
				continue
			}

			// Rare settled task recalculation: adjust agent wallet by profitDelta.
			profitDelta := alloc.ProfitQuota - rec.ProfitQuota
			if profitDelta != 0 {
				agent := agentByID[rec.AgentID]
				if agent == nil {
					return ErrAgentNotFound
				}
				agentUser := userByID[agent.UserID]
				if agentUser == nil {
					return ErrAgentInvalidUser
				}
				before := int64(agentUser.Quota)
				after := before + profitDelta
				if err := tx.Model(&User{}).Unscoped().Where("id = ?", agentUser.Id).Update("quota", after).Error; err != nil {
					return err
				}
				agentUser.Quota = int(after)

				ledgerType := AgentLedgerTypeProfitSettle
				amount := profitDelta
				if profitDelta < 0 {
					ledgerType = AgentLedgerTypeProfitReversal
					amount = -profitDelta
				}
				ledgerSubUserID := rec.SubUserID
				if rec.IsLeafHop == 0 {
					// P1-2: override hop adjustments attribute via RelatedAgentID without leaking grandchild SubUserID.
					ledgerSubUserID = 0
				}
				ledger := AgentLedger{
					IdempotencyKey:   fmt.Sprintf("profit_recalc:%d:%d:%s", rec.ID, now, common.GetRandomString(6)),
					AgentID:          rec.AgentID,
					RelatedAgentID:   rec.ChildAgentID,
					SubUserID:        ledgerSubUserID,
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
				out.WalletDeltas = append(out.WalletDeltas, AgentWalletDelta{
					AgentID:     rec.AgentID,
					AgentUserID: agentUser.Id,
					Delta:       profitDelta,
				})
			}

			if err := tx.Model(&AgentProfitRecord{}).Where("id = ?", rec.ID).Updates(map[string]any{
				"retail_quota":    alloc.RetailQuota,
				"wholesale_quota": alloc.WholesaleQuota,
				"profit_quota":    alloc.ProfitQuota,
				"updated_at":      now,
			}).Error; err != nil {
				return err
			}
		}

		if len(out.WalletDeltas) == 1 {
			out.AgentUserID = out.WalletDeltas[0].AgentUserID
			out.AgentWalletDelta = out.WalletDeltas[0].Delta
		}
		return nil
	})
	return out, err
}

// RefundAgentProfitRecordTx atomically voids all pending profit hops (zero
// wallet mutation) and reverses all settled profit hops for taskID in a single
// transaction under strict lock order: agents(id ASC) -> users(id ASC) -> agent_profit_records(id ASC).
func RefundAgentProfitRecordTx(taskID string, reason string, now int64) (AgentProfitMutationOutcome, error) {
	var out AgentProfitMutationOutcome
	if len(reason) > 255 {
		reason = reason[:255]
	}
	err := DB.Transaction(func(tx *gorm.DB) error {
		var probes []AgentProfitRecord
		if err := tx.Where("source_task_id = ?", taskID).Order("id asc").Find(&probes).Error; err != nil {
			return err
		}
		if len(probes) == 0 {
			return nil
		}

		agentIDs := make([]int64, 0, len(probes))
		recIDs := make([]int64, 0, len(probes))
		for i := range probes {
			agentIDs = append(agentIDs, probes[i].AgentID)
			recIDs = append(recIDs, probes[i].ID)
		}
		slices.Sort(agentIDs)
		agentIDs = slices.Compact(agentIDs)
		slices.Sort(recIDs)
		recIDs = slices.Compact(recIDs)

		// Fixed global lock order: 1. agents(id ASC)
		var lockedAgents []Agent
		if err := lockForUpdate(tx).Where("id IN ?", agentIDs).Order("id asc").Find(&lockedAgents).Error; err != nil {
			return err
		}
		agentByID := make(map[int64]*Agent, len(lockedAgents))
		userIDs := make([]int, 0, len(lockedAgents))
		for i := range lockedAgents {
			agentByID[lockedAgents[i].ID] = &lockedAgents[i]
			userIDs = append(userIDs, lockedAgents[i].UserID)
		}
		slices.Sort(userIDs)
		userIDs = slices.Compact(userIDs)

		// 2. users(id ASC)
		var lockedUsers []User
		if err := lockForUpdate(tx).Unscoped().Where("id IN ?", userIDs).Order("id asc").Find(&lockedUsers).Error; err != nil {
			return err
		}
		userByID := make(map[int]*User, len(lockedUsers))
		for i := range lockedUsers {
			userByID[lockedUsers[i].Id] = &lockedUsers[i]
		}

		// 3. agent_profit_records(id ASC)
		var lockedRecs []AgentProfitRecord
		if err := lockForUpdate(tx).Where("id IN ?", recIDs).Order("id asc").Find(&lockedRecs).Error; err != nil {
			return err
		}

		for i := range lockedRecs {
			rec := &lockedRecs[i]
			if rec.Status == AgentProfitStatusReversed {
				continue
			}
			if rec.IsLeafHop == 1 && rec.ConsumeSource == AgentConsumeSourceSubUser {
				out.SubUserID = rec.SubUserID
				out.RetailDelta = -rec.RetailQuota
				out.RecordCreatedAt = rec.CreatedAt
			}

			if rec.Status == AgentProfitStatusPending {
				if err := tx.Model(&AgentProfitRecord{}).Where("id = ?", rec.ID).Updates(map[string]any{
					"status":          AgentProfitStatusReversed,
					"settle_eligible": 0,
					"reversed_at":     now,
					"reverse_reason":  reason,
					"updated_at":      now,
				}).Error; err != nil {
					return err
				}
				continue
			}

			// Late refund on an already settled hop: reverse profit from that agent's wallet.
			var revLedgerID int64
			if rec.ProfitQuota > 0 {
				agent := agentByID[rec.AgentID]
				if agent == nil {
					return ErrAgentNotFound
				}
				agentUser := userByID[agent.UserID]
				if agentUser == nil {
					return ErrAgentInvalidUser
				}
				before := int64(agentUser.Quota)
				after := before - rec.ProfitQuota
				if err := tx.Model(&User{}).Unscoped().Where("id = ?", agentUser.Id).Update("quota", after).Error; err != nil {
					return err
				}
				agentUser.Quota = int(after)

				ledgerSubUserID := rec.SubUserID
				if rec.IsLeafHop == 0 {
					// P1-2: override hop reversals attribute via RelatedAgentID without leaking grandchild SubUserID.
					ledgerSubUserID = 0
				}
				ledger := AgentLedger{
					IdempotencyKey:   fmt.Sprintf("profit_rev:%d", rec.ID),
					AgentID:          rec.AgentID,
					RelatedAgentID:   rec.ChildAgentID,
					SubUserID:        ledgerSubUserID,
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
				out.WalletDeltas = append(out.WalletDeltas, AgentWalletDelta{
					AgentID:     rec.AgentID,
					AgentUserID: agentUser.Id,
					Delta:       -rec.ProfitQuota,
				})
			}

			if err := tx.Model(&AgentProfitRecord{}).Where("id = ?", rec.ID).Updates(map[string]any{
				"status":            AgentProfitStatusReversed,
				"settle_eligible":   0,
				"reversed_at":       now,
				"reverse_reason":    reason,
				"reverse_ledger_id": revLedgerID,
				"updated_at":        now,
			}).Error; err != nil {
				return err
			}
		}

		if len(out.WalletDeltas) == 1 {
			out.AgentUserID = out.WalletDeltas[0].AgentUserID
			out.AgentWalletDelta = out.WalletDeltas[0].Delta
		}
		return nil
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
