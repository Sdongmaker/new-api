package model

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const (
	AgentLedgerTypeInitBalance        = "agent_init_balance"
	AgentLedgerTypePlatformFund       = "platform_fund"
	AgentLedgerTypePlatformDeduct     = "platform_deduct"
	AgentLedgerTypeTransferToSub      = "transfer_to_sub"
	AgentLedgerTypeRecallFromSub      = "recall_from_sub"
	AgentLedgerTypeRegisterBonus      = "register_bonus"
	AgentLedgerTypeProfitSettle       = "profit_settle"
	AgentLedgerTypeProfitReversal     = "profit_reversal"
	AgentLedgerTypeSubOnlineTopUp     = "sub_online_topup"
	AgentLedgerTypeAgentOnlineFund    = "agent_online_fund"
	AgentLedgerTypeTransferToSubAgent = "transfer_to_sub_agent"
	AgentLedgerTypeRecallFromSubAgent = "recall_from_sub_agent"
	AgentLedgerTypeParentFund         = "parent_fund"
	AgentLedgerTypeParentRecall       = "parent_recall"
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
	AgentID          int64  `json:"agent_id" gorm:"not null;index:idx_al_agent_created,priority:1;index:idx_al_agent_type,priority:1;index:idx_al_agent_related,priority:1"`
	RelatedAgentID   int64  `json:"related_agent_id" gorm:"type:bigint;not null;default:0;index:idx_al_agent_related,priority:2"`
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

// buildPeerIdemKey derives a deterministic 37-char idempotency key for the
// child-side peer row of a dual-row parent<->child ledger transaction.
func buildPeerIdemKey(clientKey string) string {
	return fmt.Sprintf("peer:%x", common.Sha256Raw([]byte(clientKey))[:16])
}

// BuildPeerIdemKey exports the deterministic peer idempotency key derivation.
func BuildPeerIdemKey(clientKey string) string {
	return buildPeerIdemKey(clientKey)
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
		if agent.EffectiveLevel() != 1 || agent.ParentAgentID != 0 {
			return ErrAgentPlatformFundL1Only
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
		chain, err := GetAgentAncestorChain(tx, agent.ID)
		if err != nil {
			return err
		}
		if ResolveEffectiveAgentStatus(chain) != AgentStatusActive {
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

type CreateChildAgentParams struct {
	ParentAgentID                 int64
	Username                      string
	Password                      string
	Email                         string
	Name                          string
	SubdomainPrefix               string
	BrandName                     string
	LogoURL                       string
	FooterHTML                    string
	ContactInfo                   string
	DefaultWholesaleRatio         decimal.Decimal
	DefaultWholesaleRatioExplicit bool
	AllowedModels                 []string
	AllowedGroups                 []string
	DefaultSubUserGroup           string
	AllowSelfRegister             int
	AllowSubOnlineTopUp           *bool
	AllowSelfOnlineTopUp          *bool
	AllowCreateSubAgent           *int
	MaxSubAgents                  *int
	EnforceAPIHostIsolation       int
	RegisterWelcomeQuota          int64
	MaxSubUsers                   int
	InitialTransferQuota          int64
	IdempotencyKey                string
	Remark                        string
	OperatorUserID                int
	OperatorRole                  string
}

// CreateChildAgentTx atomically creates a brand-new user + child Agent (L2 under
// L1, or L3 under L2) + default retail pricing template + optional atomic dual-row
// initial quota transfer from the parent wallet.
// Strictly follows global lock order: agents(id ASC) -> users(id ASC).
func CreateChildAgentTx(params CreateChildAgentParams) (*Agent, *User, *AgentLedger, error) {
	if params.ParentAgentID <= 0 {
		return nil, nil, nil, ErrAgentNotFound
	}
	prefix, err := agent_setting.ValidateSubdomainPrefix(params.SubdomainPrefix)
	if err != nil {
		return nil, nil, nil, err
	}
	name := strings.TrimSpace(params.Name)
	if name == "" {
		return nil, nil, nil, newAgentValidationError("Agent name is required")
	}
	if utf8.RuneCountInString(name) > 64 {
		return nil, nil, nil, newAgentValidationError("Agent name exceeds the maximum allowed length")
	}
	username := strings.TrimSpace(params.Username)
	if username == "" || len(params.Password) < 8 {
		return nil, nil, nil, newAgentValidationError("Username and password (at least 8 characters) are required")
	}
	if params.MaxSubUsers <= 0 {
		params.MaxSubUsers = 500
	}
	if params.RegisterWelcomeQuota < 0 || params.RegisterWelcomeQuota > common.MaxWalletQuota {
		return nil, nil, nil, newAgentValidationError("Invalid register welcome quota")
	}
	if params.InitialTransferQuota < 0 || params.InitialTransferQuota > common.MaxWalletQuota {
		return nil, nil, nil, newAgentValidationError("Invalid initial transfer quota")
	}
	var explicitIdemKey string
	if params.InitialTransferQuota > 0 && strings.TrimSpace(params.IdempotencyKey) != "" {
		explicitIdemKey, err = ValidateIdempotencyKey(params.IdempotencyKey)
		if err != nil {
			return nil, nil, nil, err
		}
	}

	brandName := strings.TrimSpace(params.BrandName)
	if utf8.RuneCountInString(brandName) > 64 {
		return nil, nil, nil, newAgentValidationError("Brand name exceeds the maximum allowed length")
	}
	if brandName == "" {
		brandName = name
	}
	email := NormalizeEmail(params.Email)
	normModels := NormalizeStringList(params.AllowedModels)
	normGroups := NormalizeStringList(params.AllowedGroups)
	now := common.GetTimestamp()

	var createdAgent *Agent
	var childUser User
	var createdParentLedger *AgentLedger
	var parentUserID int
	var actualTransferred int64

	lockKeys := buildAgentUniquenessLockKeys(prefix, name, brandName)
	err = withAgentUniquenessLockTx(lockKeys, func(tx *gorm.DB) error {
		// Probe parent's ancestor path so we can lock agents strictly in id ASC order.
		var parentProbe Agent
		if err := tx.Where("id = ?", params.ParentAgentID).First(&parentProbe).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAgentNotFound
			}
			return err
		}
		lockAgentIDs := ParseAncestorPathIDs(parentProbe.AncestorPath)
		if !slices.Contains(lockAgentIDs, parentProbe.ID) {
			lockAgentIDs = append(lockAgentIDs, parentProbe.ID)
		}
		slices.Sort(lockAgentIDs)
		lockAgentIDs = slices.Compact(lockAgentIDs)

		// Fixed global lock order: 1. agents(id ASC)
		var lockedAgents []Agent
		if err := lockForUpdate(tx).Where("id IN ?", lockAgentIDs).Order("id asc").Find(&lockedAgents).Error; err != nil {
			return err
		}
		chain := make([]*Agent, 0, len(lockedAgents))
		var parent *Agent
		for i := range lockedAgents {
			chain = append(chain, &lockedAgents[i])
			if lockedAgents[i].ID == params.ParentAgentID {
				parent = &lockedAgents[i]
			}
		}
		if parent == nil {
			return ErrAgentNotFound
		}
		slices.SortFunc(chain, func(a, b *Agent) int {
			if a.EffectiveLevel() != b.EffectiveLevel() {
				return a.EffectiveLevel() - b.EffectiveLevel()
			}
			if a.ID < b.ID {
				return -1
			}
			if a.ID > b.ID {
				return 1
			}
			return 0
		})
		parentUserID = parent.UserID

		// Enforce hierarchy level cap, active ancestor chain, creation permission, and child quota cap.
		if parent.EffectiveLevel() >= AgentMaxLevel {
			return ErrAgentMaxLevelExceeded
		}
		if ResolveEffectiveAgentStatus(chain) != AgentStatusActive {
			return ErrAgentInactive
		}
		if parent.AllowCreateSubAgent == 0 {
			return ErrAgentSubAgentCreationDisabled
		}
		var currentChildren int64
		if err := tx.Model(&Agent{}).Where("parent_agent_id = ?", parent.ID).Count(&currentChildren).Error; err != nil {
			return err
		}
		if parent.MaxSubAgents <= 0 || int(currentChildren) >= parent.MaxSubAgents {
			return ErrAgentSubAgentLimitExceeded
		}

		// Enforce wholesale ratio floor: W_child >= W_parent_eff.
		parentFloor := ResolveEffectiveDefaultWholesaleRatio(chain)
		ratio := params.DefaultWholesaleRatio
		if !params.DefaultWholesaleRatioExplicit && ratio.IsZero() {
			ratio = parentFloor
		}
		if ratio.LessThan(minAgentWholesaleRatio) || ratio.GreaterThan(decimal.NewFromInt(100)) {
			return newAgentValidationError("Wholesale ratio must be between 0.000001 and 100")
		}
		if ratio.LessThan(parentFloor) {
			return ErrAgentWholesaleBelowParent
		}

		// Enforce monotonic whitelist subset against full ancestor chain.
		effModels, modelsRestricted, effGroups, groupsRestricted := ResolveEffectiveAgentWhitelist(chain)
		if !IsSubsetOfPolicy(effModels, modelsRestricted, normModels) || !IsSubsetOfPolicy(effGroups, groupsRestricted, normGroups) {
			return ErrAgentWhitelistExceedsParent
		}
		defaultGroup := strings.TrimSpace(params.DefaultSubUserGroup)
		if defaultGroup == "" {
			defaultGroup = parent.DefaultSubUserGroup
			if defaultGroup == "" {
				defaultGroup = "default"
			}
		}
		groupLayers := make([][]string, 0, len(chain)+1)
		for _, a := range chain {
			if a != nil {
				groupLayers = append(groupLayers, a.AllowedGroups)
			}
		}
		groupLayers = append(groupLayers, normGroups)
		childEffGroups, childGroupsRestricted := IntersectAllowedPolicy(groupLayers...)
		if childGroupsRestricted && !slices.Contains(childEffGroups, defaultGroup) {
			return newAgentValidationError("Default sub-user group must be included in effective allowed groups")
		}

		var prefixCount int64
		if err := tx.Model(&Agent{}).Where("subdomain_prefix = ?", prefix).Count(&prefixCount).Error; err != nil {
			return err
		}
		if prefixCount > 0 {
			return ErrAgentSubdomainTaken
		}
		if err := checkAgentNameConflictTx(tx, name, 0); err != nil {
			return err
		}
		if err := checkAgentBrandNameConflictTx(tx, brandName, 0); err != nil {
			return err
		}

		if params.InitialTransferQuota > 0 && explicitIdemKey != "" {
			var existingLedger AgentLedger
			if err := tx.Where("idempotency_key IN ?", []string{explicitIdemKey, buildPeerIdemKey(explicitIdemKey)}).First(&existingLedger).Error; err == nil {
				return ErrAgentIdempotencyConflict
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}

		// Fixed global lock order: 2. users (email lock + parent user lock)
		return withNormalizedEmailLock(tx, email, func(tx *gorm.DB) error {
			var existCount int64
			if err := tx.Unscoped().Model(&User{}).Where("username = ?", username).Count(&existCount).Error; err != nil {
				return err
			}
			if existCount > 0 {
				return newAgentValidationError("Username already exists or has been deleted")
			}

			var parentUser User
			if params.InitialTransferQuota > 0 {
				if err := lockForUpdate(tx).Where("id = ?", parent.UserID).First(&parentUser).Error; err != nil {
					return err
				}
				if int64(parentUser.Quota) < params.InitialTransferQuota {
					return ErrAgentInsufficientBalance
				}
			}

			// Brand-new child user always starts at Quota=0 so InitialWalletQuota=0;
			// optional initial funding is recorded strictly via dual-row transfer_to_sub_agent + parent_fund.
			childUser = User{
				Username:    username,
				Password:    params.Password,
				Email:       email,
				DisplayName: name,
				Role:        common.RoleCommonUser,
				Status:      common.UserStatusEnabled,
				Group:       defaultGroup,
				Quota:       0,
				InviterId:   0,
				AffCode:     common.GetRandomString(4),
			}
			if err := childUser.prepareForInsert(tx); err != nil {
				return err
			}
			childUser.SetSetting(dto.UserSetting{})
			if err := tx.Create(&childUser).Error; err != nil {
				return err
			}

			// P0-2: enforce bounded max_sub_agents granted by parent (1 <= child <= min(parent.MaxSubAgents, MaxParentAssignedSubAgents)).
			effectiveAllowSub := params.AllowCreateSubAgent
			effectiveMaxSub := params.MaxSubAgents
			if parent.EffectiveLevel()+1 < AgentMaxLevel {
				parentCap := min(parent.MaxSubAgents, MaxParentAssignedSubAgents)
				if effectiveMaxSub != nil && *effectiveMaxSub < 0 {
					return newAgentValidationError("Max sub-agents cannot be negative")
				}
				if effectiveAllowSub != nil && *effectiveAllowSub != 0 {
					if parentCap < 1 {
						return ErrAgentMaxSubAgentsExceedsParent
					}
					if effectiveMaxSub == nil || *effectiveMaxSub == 0 {
						cappedDefault := min(DefaultMaxSubAgents, parentCap)
						effectiveMaxSub = &cappedDefault
					} else if *effectiveMaxSub > parentCap {
						return ErrAgentMaxSubAgentsExceedsParent
					}
				} else if effectiveMaxSub != nil && *effectiveMaxSub > parentCap {
					return ErrAgentMaxSubAgentsExceedsParent
				}
			}

			childParams := CreateAgentParams{
				Name:                    name,
				SubdomainPrefix:         prefix,
				BrandName:               brandName,
				LogoURL:                 params.LogoURL,
				FooterHTML:              params.FooterHTML,
				ContactInfo:             params.ContactInfo,
				ParentAgent:             parent,
				AllowCreateSubAgent:     effectiveAllowSub,
				MaxSubAgents:            effectiveMaxSub,
				DefaultWholesaleRatio:   ratio,
				AllowedModels:           normModels,
				AllowedGroups:           normGroups,
				DefaultSubUserGroup:     defaultGroup,
				AllowSelfRegister:       params.AllowSelfRegister,
				AllowSubOnlineTopUp:     params.AllowSubOnlineTopUp,
				AllowSelfOnlineTopUp:    params.AllowSelfOnlineTopUp,
				EnforceAPIHostIsolation: params.EnforceAPIHostIsolation,
				RegisterWelcomeQuota:    params.RegisterWelcomeQuota,
				MaxSubUsers:             params.MaxSubUsers,
				Remark:                  params.Remark,
				OperatorUserID:          params.OperatorUserID,
				OperatorRole:            params.OperatorRole,
			}
			agent, err := createAgentEntityForUserTx(tx, &childUser, childParams, prefix, ratio, name, brandName, defaultGroup, now)
			if err != nil {
				return err
			}
			createdAgent = agent

			if params.InitialTransferQuota > 0 {
				amount := params.InitialTransferQuota
				parentBefore := int64(parentUser.Quota)
				parentAfter := parentBefore - amount
				if err := tx.Model(&User{}).Where("id = ?", parent.UserID).Update("quota", parentAfter).Error; err != nil {
					return err
				}
				if err := tx.Model(&User{}).Where("id = ?", childUser.Id).Update("quota", amount).Error; err != nil {
					return err
				}
				childUser.Quota = int(amount)

				idemKey := explicitIdemKey
				if idemKey == "" {
					idemKey = fmt.Sprintf("child_init:%d:%d", parent.ID, createdAgent.ID)
				}
				peerKey := buildPeerIdemKey(idemKey)
				remark := strings.TrimSpace(params.Remark)
				if remark == "" {
					remark = "Initial transfer on child agent creation"
				}
				opRole := defaultOperatorRole(params.OperatorRole)

				parentLedger := AgentLedger{
					IdempotencyKey:   idemKey,
					AgentID:          parent.ID,
					RelatedAgentID:   createdAgent.ID,
					SubUserID:        0,
					Type:             AgentLedgerTypeTransferToSubAgent,
					Amount:           amount,
					AgentQuotaBefore: parentBefore,
					AgentQuotaAfter:  parentAfter,
					SubQuotaBefore:   0,
					SubQuotaAfter:    amount,
					OperatorUserID:   params.OperatorUserID,
					OperatorRole:     opRole,
					RefID:            fmt.Sprintf("child_agent:%d", createdAgent.ID),
					Remark:           remark,
					CreatedAt:        now,
				}
				if err := tx.Create(&parentLedger).Error; err != nil {
					return errAgentLedgerCreateFailed{cause: err}
				}
				childLedger := AgentLedger{
					IdempotencyKey:   peerKey,
					AgentID:          createdAgent.ID,
					RelatedAgentID:   parent.ID,
					SubUserID:        0,
					Type:             AgentLedgerTypeParentFund,
					Amount:           amount,
					AgentQuotaBefore: 0,
					AgentQuotaAfter:  amount,
					SubQuotaBefore:   0, // Never leak parent's wallet balance to child.
					SubQuotaAfter:    0,
					OperatorUserID:   params.OperatorUserID,
					OperatorRole:     opRole,
					RefID:            fmt.Sprintf("parent_agent:%d", parent.ID),
					Remark:           remark,
					CreatedAt:        now,
				}
				if err := tx.Create(&childLedger).Error; err != nil {
					return errAgentLedgerCreateFailed{cause: err}
				}
				createdParentLedger = &parentLedger
				actualTransferred = amount
			}
			return nil
		})
	})
	if err != nil {
		var createErr errAgentCreateFailed
		if errors.As(err, &createErr) {
			var prefixCount int64
			if DB.Model(&Agent{}).Where("subdomain_prefix = ?", prefix).Count(&prefixCount).Error == nil && prefixCount > 0 {
				return nil, nil, nil, ErrAgentSubdomainTaken
			}
			return nil, nil, nil, createErr.cause
		}
		var ledgerErr errAgentLedgerCreateFailed
		if errors.As(err, &ledgerErr) && explicitIdemKey != "" {
			var existing AgentLedger
			if lookupErr := DB.Where("idempotency_key = ?", explicitIdemKey).First(&existing).Error; lookupErr == nil {
				return nil, nil, nil, ErrAgentIdempotencyConflict
			}
			return nil, nil, nil, ledgerErr.cause
		}
		return nil, nil, nil, err
	}

	initAgentUserSidebarConfig(&childUser)
	_ = updateUserCache(childUser)
	if actualTransferred > 0 {
		SyncAgentUserQuotaCacheDelta(parentUserID, -actualTransferred)
	}
	notifyAgentsChanged(false)
	return createdAgent, &childUser, createdParentLedger, nil
}

// TransferParentChildAgentQuotaTx atomically transfers or recalls quota between
// a direct parent agent and its child agent using dual-row double-entry ledgers
// (zero parent balance leakage to child) and anti-cashout recall limits.
// Strictly follows global lock order: agents(id ASC) -> users(id ASC).
func TransferParentChildAgentQuotaTx(parentAgentID, childAgentID int64, action string, amount int64, idempotencyKey string, operatorUserID int, remark string) (*AgentLedger, bool, error) {
	if parentAgentID <= 0 || childAgentID <= 0 || parentAgentID == childAgentID {
		return nil, false, ErrAgentNotDirectParent
	}
	idemKey, err := ValidateIdempotencyKey(idempotencyKey)
	if err != nil {
		return nil, false, err
	}
	if amount <= 0 || amount > common.MaxWalletQuota {
		return nil, false, common.NewMessage("Amount must be positive and within wallet quota limit")
	}
	var parentLedgerType, childLedgerType string
	switch action {
	case "transfer":
		parentLedgerType = AgentLedgerTypeTransferToSubAgent
		childLedgerType = AgentLedgerTypeParentFund
	case "recall":
		parentLedgerType = AgentLedgerTypeRecallFromSubAgent
		childLedgerType = AgentLedgerTypeParentRecall
	default:
		return nil, false, common.NewMessage("Action must be transfer or recall")
	}
	peerIdemKey := buildPeerIdemKey(idemKey)

	var result AgentLedger
	var replayed bool
	var parentUserID, childUserID int
	var parentDelta, childDelta int64
	now := common.GetTimestamp()

	err = DB.Transaction(func(tx *gorm.DB) error {
		// Probe parent's ancestor path to include any ancestors in a single id ASC lock.
		var parentProbe Agent
		if err := tx.Where("id = ?", parentAgentID).First(&parentProbe).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAgentNotFound
			}
			return err
		}
		lockAgentIDs := ParseAncestorPathIDs(parentProbe.AncestorPath)
		lockAgentIDs = append(lockAgentIDs, parentAgentID, childAgentID)
		slices.Sort(lockAgentIDs)
		lockAgentIDs = slices.Compact(lockAgentIDs)

		// Fixed global lock order: 1. agents(id ASC)
		var lockedAgents []Agent
		if err := lockForUpdate(tx).Where("id IN ?", lockAgentIDs).Order("id asc").Find(&lockedAgents).Error; err != nil {
			return err
		}
		var parent, child *Agent
		parentChain := make([]*Agent, 0, len(lockedAgents))
		for i := range lockedAgents {
			a := &lockedAgents[i]
			switch a.ID {
			case parentAgentID:
				parent = a
				parentChain = append(parentChain, a)
			case childAgentID:
				child = a
			default:
				parentChain = append(parentChain, a)
			}
		}
		if parent == nil || child == nil {
			return ErrAgentNotFound
		}
		if child.ParentAgentID != parent.ID {
			return ErrAgentNotDirectParent
		}
		if ResolveEffectiveAgentStatus(parentChain) != AgentStatusActive {
			return ErrAgentInactive
		}
		if parentLedgerType == AgentLedgerTypeTransferToSubAgent && child.Status != AgentStatusActive {
			return ErrAgentInactive
		}

		parentUserID = parent.UserID
		childUserID = child.UserID
		if parentUserID == childUserID {
			return ErrAgentNotDirectParent
		}

		// Check idempotency AFTER holding agents row locks.
		var existing AgentLedger
		if err := tx.Where("idempotency_key = ?", idemKey).First(&existing).Error; err == nil {
			if existing.AgentID != parentAgentID || existing.RelatedAgentID != childAgentID || existing.Type != parentLedgerType || existing.Amount != amount {
				return ErrAgentIdempotencyConflict
			}
			result = existing
			replayed = true
			return nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		// Fixed global lock order: 2. users(id ASC)
		userIDs := []int{parentUserID, childUserID}
		if userIDs[0] > userIDs[1] {
			userIDs[0], userIDs[1] = userIDs[1], userIDs[0]
		}
		var lockedUsers []User
		if err := lockForUpdate(tx).Unscoped().Where("id IN ?", userIDs).Order("id asc").Find(&lockedUsers).Error; err != nil {
			return err
		}
		var parentUser, childUser *User
		for i := range lockedUsers {
			switch lockedUsers[i].Id {
			case parentUserID:
				parentUser = &lockedUsers[i]
			case childUserID:
				childUser = &lockedUsers[i]
			}
		}
		if parentUser == nil || childUser == nil {
			return ErrAgentNotFound
		}

		parentBefore := int64(parentUser.Quota)
		childBefore := int64(childUser.Quota)
		var parentAfter, childAfter int64

		if parentLedgerType == AgentLedgerTypeTransferToSubAgent {
			if parentBefore < amount {
				return ErrAgentInsufficientBalance
			}
			if childBefore > int64(common.MaxWalletQuota)-amount {
				return ErrWalletQuotaLimitExceeded
			}
			parentAfter = parentBefore - amount
			childAfter = childBefore + amount
			parentDelta = -amount
			childDelta = amount
		} else {
			// Anti-cashout recall guard: parent can only recall up to net quota
			// transferred by parent -> child (never child's online top-up or profits).
			var netTransferred int64
			if err := tx.Model(&AgentLedger{}).
				Where("agent_id = ? AND related_agent_id = ?", parentAgentID, childAgentID).
				Select(
					"COALESCE(SUM(CASE WHEN type = ? THEN amount ELSE 0 END), 0) - COALESCE(SUM(CASE WHEN type = ? THEN amount ELSE 0 END), 0)",
					AgentLedgerTypeTransferToSubAgent, AgentLedgerTypeRecallFromSubAgent,
				).
				Scan(&netTransferred).Error; err != nil {
				return err
			}
			positiveTransferred := max(int64(0), netTransferred)
			maxRecallable := min(childBefore, positiveTransferred)
			if amount > maxRecallable {
				if amount > positiveTransferred {
					return ErrAgentRecallExceedsTransferred
				}
				return ErrAgentInsufficientBalance
			}
			if parentBefore > int64(common.MaxWalletQuota)-amount {
				return ErrWalletQuotaLimitExceeded
			}
			parentAfter = parentBefore + amount
			childAfter = childBefore - amount
			parentDelta = amount
			childDelta = -amount
		}

		if err := tx.Model(&User{}).Unscoped().Where("id = ?", parentUserID).Update("quota", parentAfter).Error; err != nil {
			return err
		}
		if err := tx.Model(&User{}).Unscoped().Where("id = ?", childUserID).Update("quota", childAfter).Error; err != nil {
			return err
		}

		cleanRemark := strings.TrimSpace(remark)
		result = AgentLedger{
			IdempotencyKey:   idemKey,
			AgentID:          parentAgentID,
			RelatedAgentID:   childAgentID,
			SubUserID:        0,
			Type:             parentLedgerType,
			Amount:           amount,
			AgentQuotaBefore: parentBefore,
			AgentQuotaAfter:  parentAfter,
			SubQuotaBefore:   childBefore,
			SubQuotaAfter:    childAfter,
			OperatorUserID:   operatorUserID,
			OperatorRole:     "agent",
			RefID:            fmt.Sprintf("child_agent:%d", childAgentID),
			Remark:           cleanRemark,
			CreatedAt:        now,
		}
		if err := tx.Create(&result).Error; err != nil {
			return errAgentLedgerCreateFailed{cause: err}
		}

		childLedger := AgentLedger{
			IdempotencyKey:   peerIdemKey,
			AgentID:          childAgentID,
			RelatedAgentID:   parentAgentID,
			SubUserID:        0,
			Type:             childLedgerType,
			Amount:           amount,
			AgentQuotaBefore: childBefore,
			AgentQuotaAfter:  childAfter,
			SubQuotaBefore:   0, // Strictly zero: never leak parent's wallet balance to child.
			SubQuotaAfter:    0,
			OperatorUserID:   operatorUserID,
			OperatorRole:     "agent",
			RefID:            fmt.Sprintf("parent_agent:%d", parentAgentID),
			Remark:           cleanRemark,
			CreatedAt:        now,
		}
		if err := tx.Create(&childLedger).Error; err != nil {
			return errAgentLedgerCreateFailed{cause: err}
		}
		return nil
	})
	if err != nil {
		var createErr errAgentLedgerCreateFailed
		if errors.As(err, &createErr) {
			var existing AgentLedger
			if lookupErr := DB.Where("idempotency_key IN ?", []string{idemKey, peerIdemKey}).First(&existing).Error; lookupErr == nil {
				if existing.IdempotencyKey == idemKey && existing.AgentID == parentAgentID && existing.RelatedAgentID == childAgentID && existing.Type == parentLedgerType && existing.Amount == amount {
					return &existing, true, nil
				}
				return nil, false, ErrAgentIdempotencyConflict
			}
			return nil, false, createErr.cause
		}
		return nil, false, err
	}
	if !replayed {
		SyncAgentUserQuotaCacheDelta(parentUserID, parentDelta)
		SyncAgentUserQuotaCacheDelta(childUserID, childDelta)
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
	SubUsername      string `json:"sub_username,omitempty"`
	RelatedAgentName string `json:"related_agent_name,omitempty"`
	RelatedAgentCode string `json:"related_agent_code,omitempty"`
}

func ListAgentLedgers(agentID int64, filter AgentLedgerFilter, startIdx, num int) ([]*AgentLedgerRow, int64, error) {
	tx := DB.Model(&AgentLedger{}).Where("agent_id = ?", agentID)
	if filter.Type != "" {
		tx = tx.Where("type = ?", filter.Type)
	}
	if filter.SubUserID > 0 {
		// P1-2: restrict sub_user_id filtering to direct sub-user rows only,
		// preventing ?sub_user_id= oracle probes against parent/child override rows.
		tx = tx.Where("related_agent_id = 0 AND sub_user_id = ?", filter.SubUserID)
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
	relatedAgentIDSet := make(map[int64]struct{}, len(ledgers))
	for _, l := range ledgers {
		if l == nil {
			continue
		}
		if l.SubUserID > 0 && l.RelatedAgentID == 0 {
			subIDSet[l.SubUserID] = struct{}{}
		}
		if l.RelatedAgentID > 0 {
			relatedAgentIDSet[l.RelatedAgentID] = struct{}{}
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
	relatedAgentMap := make(map[int64]struct {
		Name string
		Code string
	}, len(relatedAgentIDSet))
	if len(relatedAgentIDSet) > 0 && DB != nil {
		relatedIDs := make([]int64, 0, len(relatedAgentIDSet))
		for id := range relatedAgentIDSet {
			relatedIDs = append(relatedIDs, id)
		}
		var relAgents []struct {
			ID   int64
			Name string
			Code string
		}
		if err := DB.Model(&Agent{}).Select("id, name, code").Where("id IN ?", relatedIDs).Scan(&relAgents).Error; err == nil {
			for _, a := range relAgents {
				relatedAgentMap[a.ID] = struct {
					Name string
					Code string
				}{Name: a.Name, Code: a.Code}
			}
		}
	}
	rows := make([]*AgentLedgerRow, 0, len(ledgers))
	for _, l := range ledgers {
		if l == nil {
			continue
		}
		ledgerCopy := *l
		subUsername := ""
		if ledgerCopy.RelatedAgentID > 0 {
			// P1-2: never expose indirect grandchild customer ID/username on child-attributed rows.
			ledgerCopy.SubUserID = 0
		} else {
			subUsername = usernameMap[ledgerCopy.SubUserID]
		}
		rel := relatedAgentMap[ledgerCopy.RelatedAgentID]
		rows = append(rows, &AgentLedgerRow{
			AgentLedger:      ledgerCopy,
			SubUsername:      subUsername,
			RelatedAgentName: rel.Name,
			RelatedAgentCode: rel.Code,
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
