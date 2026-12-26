package model

import (
	"github.com/gin-gonic/gin"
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
	AgentID            int64         `json:"agent_id" gorm:"not null;index:idx_apr_agent_status_settle,priority:1;index:idx_apr_agent_created,priority:1"`
	SubUserID          int           `json:"sub_user_id" gorm:"not null;index:idx_apr_sub_created,priority:1"`
	ModelName          string        `json:"model_name" gorm:"type:varchar(128);not null;index"`
	IsAsyncTask        int           `json:"is_async_task" gorm:"not null;default:0"`
	UpstreamGroupRatio DecimalString `json:"upstream_group_ratio" gorm:"type:decimal(18,6);not null;default:1"`
	WholesaleRatio     DecimalString `json:"wholesale_ratio" gorm:"type:decimal(18,6);not null"`
	RetailRatio        DecimalString `json:"retail_ratio" gorm:"type:decimal(18,6);not null"`
	PricingSnapshot    JSONText      `json:"pricing_snapshot" gorm:"type:text"`
	RetailQuota        int64         `json:"retail_quota" gorm:"type:bigint;not null;default:0"`
	WholesaleQuota     int64         `json:"wholesale_quota" gorm:"type:bigint;not null;default:0"`
	ProfitQuota        int64         `json:"profit_quota" gorm:"type:bigint;not null;default:0"`
	Status             string        `json:"status" gorm:"type:varchar(16);not null;index:idx_apr_agent_status_settle,priority:2"`
	SettleEligible     int           `json:"settle_eligible" gorm:"not null;default:0;index:idx_apr_agent_status_settle,priority:3"`
	SettleAfter        int64         `json:"settle_after" gorm:"type:bigint;not null;default:0;index:idx_apr_agent_status_settle,priority:4"`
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
