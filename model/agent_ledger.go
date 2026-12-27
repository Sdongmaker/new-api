package model

import (
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"gorm.io/gorm"
)

const (
	AgentLedgerTypeInitBalance     = "agent_init_balance"
	AgentLedgerTypePlatformFund    = "platform_fund"
	AgentLedgerTypePlatformDeduct  = "platform_deduct"
	AgentLedgerTypeTransferToSub   = "transfer_to_sub"
	AgentLedgerTypeRecallFromSub   = "recall_from_sub"
	AgentLedgerTypeRegisterBonus   = "register_bonus"
	AgentLedgerTypeProfitSettle    = "profit_settle"
	AgentLedgerTypeProfitReversal  = "profit_reversal"
	AgentLedgerTypeSubOnlineTopUp  = "sub_online_topup"
	AgentLedgerTypeAgentOnlineFund = "agent_online_fund"
)

// errAgentLedgerCreateFailed wraps an agent_ledger insert failure so the
// surrounding transaction ALWAYS rolls back (preventing double wallet writes on
// MySQL/SQLite and SQLSTATE 25P02 on PostgreSQL) before re-checking outside TX.
type errAgentLedgerCreateFailed struct {
	cause error
}

func (e errAgentLedgerCreateFailed) Error() string {
	return e.cause.Error()
}

func (e errAgentLedgerCreateFailed) Unwrap() error {
	return e.cause
}

type AgentLedger struct {
	ID               int64  `json:"id" gorm:"primaryKey"`
	IdempotencyKey   string `json:"idempotency_key" gorm:"type:varchar(128);not null;uniqueIndex:uk_al_idempotency_key"`
	AgentID          int64  `json:"agent_id" gorm:"not null;index:idx_al_agent_created,priority:1;index:idx_al_agent_type,priority:1"`
	SubUserID        int    `json:"sub_user_id" gorm:"not null;default:0;index:idx_al_sub_user"`
	Type             string `json:"type" gorm:"type:varchar(32);not null;index:idx_al_agent_type,priority:2"`
	Amount           int64  `json:"amount" gorm:"type:bigint;not null"`
	AgentQuotaBefore int64  `json:"agent_quota_before" gorm:"type:bigint;not null"`
	AgentQuotaAfter  int64  `json:"agent_quota_after" gorm:"type:bigint;not null"`
	SubQuotaBefore   int64  `json:"sub_quota_before" gorm:"type:bigint;not null;default:0"`
	SubQuotaAfter    int64  `json:"sub_quota_after" gorm:"type:bigint;not null;default:0"`
	OperatorUserID   int    `json:"operator_user_id" gorm:"not null;default:0"`
	OperatorRole     string `json:"operator_role" gorm:"type:varchar(16);not null;default:'system'"`
	RefID            string `json:"ref_id" gorm:"type:varchar(128);not null;default:'';index"`
	Remark           string `json:"remark" gorm:"type:varchar(255);not null;default:''"`
	CreatedAt        int64  `json:"created_at" gorm:"type:bigint;not null;index:idx_al_agent_created,priority:2"`
}

func (AgentLedger) TableName() string {
	return "agent_ledger"
}

func ValidateIdempotencyKey(key string) (string, error) {
	key = strings.TrimSpace(key)
	if len(key) < 8 || len(key) > 128 {
		return "", common.NewMessage("Invalid idempotency key")
	}
	return key, nil
}

// PlatformFundAgentTx atomically funds or deducts an agent's prepaid wallet pool
// with strict idempotency_key deduplication and lockForUpdate(tx) row locking.
// P0-1: locks agent row BEFORE checking idempotency, and on any unique insert
// race rolls back the entire transaction before re-checking outside the TX.
func PlatformFundAgentTx(agentID int64, action string, amount int64, idempotencyKey string, operatorUserID int, operatorRole string, remark string) (*AgentLedger, bool, error) {
	idemKey, err := ValidateIdempotencyKey(idempotencyKey)
	if err != nil {
		return nil, false, err
	}
	if amount <= 0 || amount > common.MaxWalletQuota {
		return nil, false, common.NewMessage("Amount must be positive and within wallet quota limit")
	}
	var ledgerType string
	switch action {
	case "fund":
		ledgerType = AgentLedgerTypePlatformFund
	case "deduct":
		ledgerType = AgentLedgerTypePlatformDeduct
	default:
		return nil, false, common.NewMessage("Action must be fund or deduct")
	}

	var result AgentLedger
	var replayed bool
	var agentUserID int
	var delta int64
	now := common.GetTimestamp()

	err = DB.Transaction(func(tx *gorm.DB) error {
		// Fixed lock order: 1. agents (serializes same-agent funding & idempotency check)
		var agent Agent
		if err := lockForUpdate(tx).Where("id = ?", agentID).First(&agent).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAgentNotFound
			}
			return err
		}
		agentUserID = agent.UserID

		// Check idempotency AFTER holding the agent row lock.
		var existing AgentLedger
		if err := tx.Where("idempotency_key = ?", idemKey).First(&existing).Error; err == nil {
			if existing.AgentID != agentID || existing.Type != ledgerType || existing.Amount != amount {
				return ErrAgentIdempotencyConflict
			}
			result = existing
			replayed = true
			return nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		// 2. users
		var user User
		if err := lockForUpdate(tx).Where("id = ?", agent.UserID).First(&user).Error; err != nil {
			return err
		}
		before := int64(user.Quota)
		var after int64
		if ledgerType == AgentLedgerTypePlatformFund {
			if before > int64(common.MaxWalletQuota)-amount {
				return ErrWalletQuotaLimitExceeded
			}
			after = before + amount
			delta = amount
		} else {
			if before < amount {
				return ErrAgentInsufficientBalance
			}
			after = before - amount
			delta = -amount
		}

		if err := tx.Model(&User{}).Where("id = ?", user.Id).Update("quota", after).Error; err != nil {
			return err
		}

		result = AgentLedger{
			IdempotencyKey:   idemKey,
			AgentID:          agentID,
			SubUserID:        0,
			Type:             ledgerType,
			Amount:           amount,
			AgentQuotaBefore: before,
			AgentQuotaAfter:  after,
			SubQuotaBefore:   0,
			SubQuotaAfter:    0,
			OperatorUserID:   operatorUserID,
			OperatorRole:     defaultOperatorRole(operatorRole),
			RefID:            agent.Code,
			Remark:           strings.TrimSpace(remark),
			CreatedAt:        now,
		}
		if err := tx.Create(&result).Error; err != nil {
			// Must return error so DB.Transaction rolls back the users.quota update cleanly.
			return errAgentLedgerCreateFailed{cause: err}
		}
		return nil
	})
	if err != nil {
		var createErr errAgentLedgerCreateFailed
		if errors.As(err, &createErr) {
			// Transaction has rolled back cleanly. Re-check idempotency_key outside TX.
			var existing AgentLedger
			if lookupErr := DB.Where("idempotency_key = ?", idemKey).First(&existing).Error; lookupErr == nil {
				if existing.AgentID == agentID && existing.Type == ledgerType && existing.Amount == amount {
					return &existing, true, nil
				}
				return nil, false, ErrAgentIdempotencyConflict
			}
			return nil, false, createErr.cause
		}
		return nil, false, err
	}
	if !replayed && delta != 0 {
		SyncAgentUserQuotaCacheDelta(agentUserID, delta)
	}
	return &result, replayed, nil
}

// TransferAgentSubUserQuotaTx atomically transfers quota between an agent and one
// of its sub-users using fixed lock order: agents -> users (id ASC) -> agent_sub_users.
// P1-7: locks agent first, checks idempotency under lock, and rolls back before
// re-checking outside TX on any unique insert conflict.
func TransferAgentSubUserQuotaTx(agentID int64, subUserID int, action string, amount int64, idempotencyKey string, operatorUserID int, remark string) (*AgentLedger, bool, error) {
	idemKey, err := ValidateIdempotencyKey(idempotencyKey)
	if err != nil {
		return nil, false, err
	}
	if amount <= 0 || amount > common.MaxWalletQuota {
		return nil, false, common.NewMessage("Amount must be positive and within wallet quota limit")
	}
	var ledgerType string
	switch action {
	case "transfer":
		ledgerType = AgentLedgerTypeTransferToSub
	case "recall":
		ledgerType = AgentLedgerTypeRecallFromSub
	default:
		return nil, false, common.NewMessage("Action must be transfer or recall")
	}

	var result AgentLedger
	var replayed bool
	var agentUserID int
	var agentDelta, subDelta int64
	now := common.GetTimestamp()

	err = DB.Transaction(func(tx *gorm.DB) error {
		// Fixed lock order: 1. agents
		var agent Agent
		if err := lockForUpdate(tx).Where("id = ?", agentID).First(&agent).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAgentNotFound
			}
			return err
		}
		if agent.Status != AgentStatusActive {
			return ErrAgentInactive
		}
		agentUserID = agent.UserID
		if agentUserID == subUserID {
			return ErrAgentSubUserNotFound
		}

		// Check idempotency AFTER acquiring agent row lock.
		var existing AgentLedger
		if err := tx.Where("idempotency_key = ?", idemKey).First(&existing).Error; err == nil {
			if existing.AgentID != agentID || existing.SubUserID != subUserID || existing.Type != ledgerType || existing.Amount != amount {
				return ErrAgentIdempotencyConflict
			}
			result = existing
			replayed = true
			return nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		// 2. users ordered by id ASC to prevent AB-BA deadlocks
		userIDs := []int{agentUserID, subUserID}
		if userIDs[0] > userIDs[1] {
			userIDs[0], userIDs[1] = userIDs[1], userIDs[0]
		}
		var lockedUsers []User
		if err := lockForUpdate(tx).Where("id IN ?", userIDs).Order("id asc").Find(&lockedUsers).Error; err != nil {
			return err
		}
		var agentUser, subUser *User
		for i := range lockedUsers {
			switch lockedUsers[i].Id {
			case agentUserID:
				agentUser = &lockedUsers[i]
			case subUserID:
				subUser = &lockedUsers[i]
			}
		}
		if agentUser == nil || subUser == nil {
			return ErrAgentSubUserNotFound
		}

		// 3. agent_sub_users (enforces agent ownership — IDOR prevention)
		var subRel AgentSubUser
		if err := lockForUpdate(tx).Where("agent_id = ? AND user_id = ?", agentID, subUserID).First(&subRel).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAgentSubUserNotFound
			}
			return err
		}

		agentBefore := int64(agentUser.Quota)
		subBefore := int64(subUser.Quota)
		var agentAfter, subAfter int64

		if ledgerType == AgentLedgerTypeTransferToSub {
			if agentBefore < amount {
				return ErrAgentInsufficientBalance
			}
			if subBefore > int64(common.MaxWalletQuota)-amount {
				return ErrWalletQuotaLimitExceeded
			}
			agentAfter = agentBefore - amount
			subAfter = subBefore + amount
			agentDelta = -amount
			subDelta = amount
		} else {
			var netTransferred int64
			if err := tx.Model(&AgentLedger{}).
				Where("agent_id = ? AND sub_user_id = ?", agentID, subUserID).
				Select(
					"COALESCE(SUM(CASE WHEN type IN (?, ?) THEN amount ELSE 0 END), 0) - COALESCE(SUM(CASE WHEN type = ? THEN amount ELSE 0 END), 0)",
					AgentLedgerTypeTransferToSub, AgentLedgerTypeRegisterBonus, AgentLedgerTypeRecallFromSub,
				).
				Scan(&netTransferred).Error; err != nil {
				return err
			}
			positiveTransferred := max(int64(0), netTransferred)
			maxRecallable := min(subBefore, positiveTransferred)
			if amount > maxRecallable {
				if amount > positiveTransferred {
					return ErrAgentRecallExceedsTransferred
				}
				return ErrAgentInsufficientBalance
			}
			if agentBefore > int64(common.MaxWalletQuota)-amount {
				return ErrWalletQuotaLimitExceeded
			}
			agentAfter = agentBefore + amount
			subAfter = subBefore - amount
			agentDelta = amount
			subDelta = -amount
		}

		if err := tx.Model(&User{}).Where("id = ?", agentUserID).Update("quota", agentAfter).Error; err != nil {
			return err
		}
		if err := tx.Model(&User{}).Where("id = ?", subUserID).Update("quota", subAfter).Error; err != nil {
			return err
		}

		result = AgentLedger{
			IdempotencyKey:   idemKey,
			AgentID:          agentID,
			SubUserID:        subUserID,
			Type:             ledgerType,
			Amount:           amount,
			AgentQuotaBefore: agentBefore,
			AgentQuotaAfter:  agentAfter,
			SubQuotaBefore:   subBefore,
			SubQuotaAfter:    subAfter,
			OperatorUserID:   operatorUserID,
			OperatorRole:     "agent",
			RefID:            fmt.Sprintf("sub:%d", subUserID),
			Remark:           strings.TrimSpace(remark),
			CreatedAt:        now,
		}
		if err := tx.Create(&result).Error; err != nil {
			return errAgentLedgerCreateFailed{cause: err}
		}
		return nil
	})
	if err != nil {
		var createErr errAgentLedgerCreateFailed
		if errors.As(err, &createErr) {
			var existing AgentLedger
			if lookupErr := DB.Where("idempotency_key = ?", idemKey).First(&existing).Error; lookupErr == nil {
				if existing.AgentID == agentID && existing.SubUserID == subUserID && existing.Type == ledgerType && existing.Amount == amount {
					return &existing, true, nil
				}
				return nil, false, ErrAgentIdempotencyConflict
			}
			return nil, false, createErr.cause
		}
		return nil, false, err
	}
	if !replayed {
		SyncAgentUserQuotaCacheDelta(agentUserID, agentDelta)
		SyncAgentUserQuotaCacheDelta(subUserID, subDelta)
	}
	return &result, replayed, nil
}

type AgentLedgerFilter struct {
	Type           string
	SubUserID      int
	StartTimestamp int64
	EndTimestamp   int64
}

type AgentLedgerRow struct {
	AgentLedger
	SubUsername string `json:"sub_username,omitempty"`
}

func ListAgentLedgers(agentID int64, filter AgentLedgerFilter, startIdx, num int) ([]*AgentLedgerRow, int64, error) {
	tx := DB.Model(&AgentLedger{}).Where("agent_id = ?", agentID)
	if filter.Type != "" {
		tx = tx.Where("type = ?", filter.Type)
	}
	if filter.SubUserID > 0 {
		tx = tx.Where("sub_user_id = ?", filter.SubUserID)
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
	var ledgers []*AgentLedger
	if err := tx.Order("id desc").Limit(num).Offset(startIdx).Find(&ledgers).Error; err != nil {
		return nil, 0, err
	}
	subIDSet := make(map[int]struct{}, len(ledgers))
	for _, l := range ledgers {
		if l != nil && l.SubUserID > 0 {
			subIDSet[l.SubUserID] = struct{}{}
		}
	}
	usernameMap := make(map[int]string, len(subIDSet))
	if len(subIDSet) > 0 && DB != nil {
		subIDs := make([]int, 0, len(subIDSet))
		for id := range subIDSet {
			subIDs = append(subIDs, id)
		}
		var users []User
		if err := DB.Unscoped().Select("id, username").Where("id IN ?", subIDs).Find(&users).Error; err == nil {
			for _, u := range users {
				usernameMap[u.Id] = u.Username
			}
		}
	}
	rows := make([]*AgentLedgerRow, 0, len(ledgers))
	for _, l := range ledgers {
		if l == nil {
			continue
		}
		rows = append(rows, &AgentLedgerRow{
			AgentLedger: *l,
			SubUsername: usernameMap[l.SubUserID],
		})
	}
	return rows, total, nil
}

// RecordAgentOnlineTopUpInTx atomically appends an immutable agent_ledger record
// inside a top-up settlement transaction when userID is an agent sub-user or an
// agent owner. It uses plain non-locking snapshot reads on agent_sub_users and
// agents so no lock-order cycle can form with agents -> users(id ASC).
// In-flight callbacks are NEVER rejected even if the agent/sub-user was paused
// or sub-user online top-up was disabled after checkout.
func RecordAgentOnlineTopUpInTx(tx *gorm.DB, userID int, creditedQuota int, provider, tradeNo, operatorRole string) error {
	if !agent_setting.IsEnabled() || creditedQuota <= 0 || userID <= 0 || tx == nil {
		return nil
	}

	now := common.GetTimestamp()
	cleanProvider := strings.TrimSpace(provider)
	if cleanProvider == "" {
		cleanProvider = "online"
	}
	refID := strings.TrimSpace(tradeNo)
	if len(refID) > 128 {
		refID = refID[:128]
	}

	buildIdemKey := func(prefix, raw string) string {
		key := prefix + raw
		if len(key) <= 128 {
			return key
		}
		return fmt.Sprintf("%s%x", prefix, common.Sha256Raw([]byte(raw))[:16])
	}

	// 1. Check whether userID is an agent sub-user (non-locking read).
	var sub AgentSubUser
	if err := tx.Where("user_id = ?", userID).First(&sub).Error; err == nil {
		var u User
		if err := tx.Select("quota").Where("id = ?", userID).First(&u).Error; err != nil {
			return err
		}
		after := int64(u.Quota)
		before := after - int64(creditedQuota)
		ledger := AgentLedger{
			IdempotencyKey:   buildIdemKey("sub_topup:", tradeNo),
			AgentID:          sub.AgentID,
			SubUserID:        userID,
			Type:             AgentLedgerTypeSubOnlineTopUp,
			Amount:           int64(creditedQuota),
			AgentQuotaBefore: 0,
			AgentQuotaAfter:  0,
			SubQuotaBefore:   before,
			SubQuotaAfter:    after,
			OperatorUserID:   0,
			OperatorRole:     defaultOperatorRole(operatorRole),
			RefID:            refID,
			Remark:           fmt.Sprintf("Sub-user online top-up (%s)", cleanProvider),
			CreatedAt:        now,
		}
		return tx.Create(&ledger).Error
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}

	// 2. Else check whether userID is an agent owner (non-locking read).
	var agent Agent
	if err := tx.Where("user_id = ?", userID).First(&agent).Error; err == nil {
		var u User
		if err := tx.Select("quota").Where("id = ?", userID).First(&u).Error; err != nil {
			return err
		}
		after := int64(u.Quota)
		before := after - int64(creditedQuota)
		ledger := AgentLedger{
			IdempotencyKey:   buildIdemKey("agent_topup:", tradeNo),
			AgentID:          agent.ID,
			SubUserID:        0,
			Type:             AgentLedgerTypeAgentOnlineFund,
			Amount:           int64(creditedQuota),
			AgentQuotaBefore: before,
			AgentQuotaAfter:  after,
			SubQuotaBefore:   0,
			SubQuotaAfter:    0,
			OperatorUserID:   0,
			OperatorRole:     defaultOperatorRole(operatorRole),
			RefID:            refID,
			Remark:           fmt.Sprintf("Agent online self top-up (%s)", cleanProvider),
			CreatedAt:        now,
		}
		return tx.Create(&ledger).Error
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}

	// 3. Regular direct platform user.
	return nil
}
