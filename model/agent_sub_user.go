package model

import (
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"gorm.io/gorm"
)

const (
	AgentSubUserStatusActive   = 1
	AgentSubUserStatusDisabled = 2

	AgentSubUserSourceCreate       = "agent_create"
	AgentSubUserSourceSelfRegister = "self_register"
)

type AgentSubUser struct {
	ID                int64          `json:"id" gorm:"primaryKey"`
	AgentID           int64          `json:"agent_id" gorm:"not null;index:idx_asu_agent_status,priority:1;index:idx_asu_agent_template,priority:1"`
	UserID            int            `json:"user_id" gorm:"not null;uniqueIndex:uk_asu_user_id"`
	Status            int            `json:"status" gorm:"not null;default:1;index:idx_asu_agent_status,priority:2"`
	Source            string         `json:"source" gorm:"type:varchar(24);not null;default:'agent_create'"`
	PricingTemplateID int64          `json:"pricing_template_id" gorm:"not null;default:0;index:idx_asu_agent_template,priority:2"`
	AllowedModels     StringListJSON `json:"allowed_models" gorm:"type:text"`
	AllowedGroups     StringListJSON `json:"allowed_groups" gorm:"type:text"`
	DailyQuotaLimit   int64          `json:"daily_quota_limit" gorm:"type:bigint;not null;default:0"`
	TotalQuotaLimit   int64          `json:"total_quota_limit" gorm:"type:bigint;not null;default:0"`
	Remark            string         `json:"remark" gorm:"type:varchar(255);not null;default:''"`
	CreatedAt         int64          `json:"created_at" gorm:"type:bigint;not null;index"`
	UpdatedAt         int64          `json:"updated_at" gorm:"type:bigint;not null"`
}

func (AgentSubUser) TableName() string {
	return "agent_sub_users"
}

func GetAgentSubUserByUserID(userID int) (*AgentSubUser, error) {
	if userID <= 0 {
		return nil, ErrAgentSubUserNotFound
	}
	var sub AgentSubUser
	if err := DB.Where("user_id = ?", userID).First(&sub).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAgentSubUserNotFound
		}
		return nil, err
	}
	return &sub, nil
}

func GetAgentSubUserByAgentAndUserID(agentID int64, userID int) (*AgentSubUser, error) {
	if agentID <= 0 || userID <= 0 {
		return nil, ErrAgentSubUserNotFound
	}
	var sub AgentSubUser
	if err := DB.Where("agent_id = ? AND user_id = ?", agentID, userID).First(&sub).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAgentSubUserNotFound
		}
		return nil, err
	}
	return &sub, nil
}

func CountAgentSubUsers(agentID int64) (int64, error) {
	var count int64
	if err := DB.Model(&AgentSubUser{}).Where("agent_id = ?", agentID).Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

// IsUserAgentOrSubUser reports whether userID is either an agent or an agent sub-user.
func IsUserAgentOrSubUser(userID int) (isAgent bool, isSubUser bool, err error) {
	if userID <= 0 {
		return false, false, nil
	}
	var agentCount int64
	if err = DB.Model(&Agent{}).Where("user_id = ?", userID).Count(&agentCount).Error; err != nil {
		return false, false, err
	}
	if agentCount > 0 {
		return true, false, nil
	}
	var subCount int64
	if err = DB.Model(&AgentSubUser{}).Where("user_id = ?", userID).Count(&subCount).Error; err != nil {
		return false, false, err
	}
	return false, subCount > 0, nil
}

type AgentSubUserListFilter struct {
	Status            int
	PricingTemplateID int64
	Keyword           string
}

type AgentSubUserRow struct {
	AgentSubUser
	Username           string `json:"username"`
	DisplayName        string `json:"display_name"`
	Email              string `json:"email"`
	UserStatus         int    `json:"user_status"`
	Group              string `json:"group"`
	Quota              int64  `json:"quota"`
	UsedQuota          int64  `json:"used_quota"`
	RequestCount       int    `json:"request_count"`
	MaxRecallableQuota int64  `json:"max_recallable_quota" gorm:"-"`
}

func ListAgentSubUsers(agentID int64, filter AgentSubUserListFilter, startIdx, num int) ([]*AgentSubUserRow, int64, error) {
	groupCol := commonGroupCol
	if groupCol == "" {
		if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
			groupCol = `"group"`
		} else {
			groupCol = "`group`"
		}
	}
	tx := DB.Table("agent_sub_users").
		Select("agent_sub_users.*, users.username, users.display_name, users.email, users.status AS user_status, users."+groupCol+" AS "+groupCol+", users.quota, users.used_quota, users.request_count").
		Joins("JOIN users ON users.id = agent_sub_users.user_id AND users.deleted_at IS NULL").
		Where("agent_sub_users.agent_id = ?", agentID)
	if filter.Status > 0 {
		tx = tx.Where("agent_sub_users.status = ?", filter.Status)
	}
	if filter.PricingTemplateID > 0 {
		tx = tx.Where("agent_sub_users.pricing_template_id = ?", filter.PricingTemplateID)
	}
	if kw := strings.TrimSpace(filter.Keyword); kw != "" {
		like := "%" + kw + "%"
		tx = tx.Where("users.username LIKE ? OR users.display_name LIKE ? OR users.email LIKE ? OR agent_sub_users.remark LIKE ?", like, like, like, like)
	}
	var total int64
	if err := tx.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []*AgentSubUserRow
	if err := tx.Order("agent_sub_users.id desc").Limit(num).Offset(startIdx).Scan(&rows).Error; err != nil {
		return nil, 0, err
	}
	if len(rows) > 0 {
		subUserIDs := make([]int, 0, len(rows))
		for _, row := range rows {
			subUserIDs = append(subUserIDs, row.UserID)
		}
		var transferRows []struct {
			SubUserID      int
			NetTransferred int64
		}
		if err := DB.Model(&AgentLedger{}).
			Where("agent_id = ? AND sub_user_id IN ?", agentID, subUserIDs).
			Select(
				"sub_user_id, COALESCE(SUM(CASE WHEN type IN (?, ?) THEN amount ELSE 0 END), 0) - COALESCE(SUM(CASE WHEN type = ? THEN amount ELSE 0 END), 0) AS net_transferred",
				AgentLedgerTypeTransferToSub, AgentLedgerTypeRegisterBonus, AgentLedgerTypeRecallFromSub,
			).
			Group("sub_user_id").
			Scan(&transferRows).Error; err != nil {
			return nil, 0, err
		}
		netBySub := make(map[int]int64, len(transferRows))
		for _, tr := range transferRows {
			netBySub[tr.SubUserID] = tr.NetTransferred
		}
		for _, row := range rows {
			row.MaxRecallableQuota = max(int64(0), min(row.Quota, max(int64(0), netBySub[row.UserID])))
		}
	}
	return rows, total, nil
}

type CreateAgentSubUserParams struct {
	AgentID              int64
	Username             string
	DisplayName          string
	Password             string
	AllowEmptyPassword   bool
	Email                string
	Source               string
	PricingTemplateID    int64
	AllowedModels        []string
	AllowedGroups        []string
	DailyQuotaLimit      int64
	TotalQuotaLimit      int64
	Remark               string
	InitialTransferQuota int64
	TransferLedgerType   string // transfer_to_sub or register_bonus
	AllowZeroIfLowFund   bool   // for self-register welcome bonus when agent balance is insufficient
	IdempotencyKey       string
	OperatorUserID       int
	OperatorRole         string
	OAuthBinding         *UserOAuthBinding
	RequireSelfRegister  bool
}

var (
	errAgentSubUserUsernameTaken = errors.New("username already exists or has been deleted")
	ErrAgentSelfRegisterDisabled = errors.New("agent self-registration is disabled")
)

// CreateAgentSubUserTx atomically creates a zero-platform-bonus user and binds
// it to agent_sub_users, optionally binding a custom OAuth identity and
// transferring an initial quota from the agent.
// Lock order strictly follows: agents -> withNormalizedEmailLock(users) -> agent_sub_users -> user_oauth_bindings.
func CreateAgentSubUserTx(params CreateAgentSubUserParams) (*User, *AgentSubUser, *AgentLedger, error) {
	username := strings.TrimSpace(params.Username)
	if username == "" {
		return nil, nil, nil, common.NewMessage("Username is required")
	}
	if params.Password == "" {
		if !params.AllowEmptyPassword {
			return nil, nil, nil, common.NewMessage("Password must be at least 8 characters")
		}
	} else if len(params.Password) < 8 {
		return nil, nil, nil, common.NewMessage("Password must be at least 8 characters")
	}
	if params.OAuthBinding != nil {
		if params.OAuthBinding.ProviderId <= 0 || strings.TrimSpace(params.OAuthBinding.ProviderUserId) == "" {
			return nil, nil, nil, common.NewMessage("Invalid OAuth binding")
		}
	}
	if params.InitialTransferQuota < 0 || params.InitialTransferQuota > common.MaxWalletQuota {
		return nil, nil, nil, common.NewMessage("Invalid initial transfer quota")
	}
	if params.DailyQuotaLimit < 0 || params.DailyQuotaLimit > common.MaxWalletQuota {
		return nil, nil, nil, common.NewMessage("Invalid daily quota limit")
	}
	if params.TotalQuotaLimit < 0 || params.TotalQuotaLimit > common.MaxWalletQuota {
		return nil, nil, nil, common.NewMessage("Invalid total quota limit")
	}
	source := strings.TrimSpace(params.Source)
	if source == "" {
		source = AgentSubUserSourceCreate
	}
	ledgerType := strings.TrimSpace(params.TransferLedgerType)
	if ledgerType == "" {
		ledgerType = AgentLedgerTypeTransferToSub
	}
	displayName := strings.TrimSpace(params.DisplayName)
	if displayName == "" {
		displayName = username
	}
	email := NormalizeEmail(params.Email)
	normalizedModels := NormalizeStringList(params.AllowedModels)
	normalizedGroups := NormalizeStringList(params.AllowedGroups)
	explicitIdemKey := strings.TrimSpace(params.IdempotencyKey)
	now := common.GetTimestamp()

	var createdUser User
	var createdSub AgentSubUser
	var createdLedger *AgentLedger
	var agentUserID int
	var actualTransferred int64

	err := DB.Transaction(func(tx *gorm.DB) error {
		// P1-1: Fixed global lock order — lock agents FIRST before withNormalizedEmailLock (which locks users).
		var agent Agent
		if err := lockForUpdate(tx).Where("id = ?", params.AgentID).First(&agent).Error; err != nil {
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
		if params.RequireSelfRegister && agent.AllowSelfRegister == 0 {
			return ErrAgentSelfRegisterDisabled
		}
		agentUserID = agent.UserID

		// P0-2 + P0-6: enforce sub-user whitelists are strict subsets of effective ancestor chain whitelists.
		effModels, modelsRestricted, effGroups, groupsRestricted := ResolveEffectiveAgentWhitelist(chain)
		if !IsSubsetOfPolicy(effModels, modelsRestricted, normalizedModels) || !IsSubsetOfPolicy(effGroups, groupsRestricted, normalizedGroups) {
			return ErrAgentSubUserWhitelistExceedsAgent
		}

		// P1-7: check explicit idempotency key after acquiring agent lock.
		if params.InitialTransferQuota > 0 && explicitIdemKey != "" {
			var existingLedger AgentLedger
			if err := tx.Where("idempotency_key = ?", explicitIdemKey).First(&existingLedger).Error; err == nil {
				return ErrAgentIdempotencyConflict
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}

		return withNormalizedEmailLock(tx, email, func(tx *gorm.DB) error {
			var currentCount int64
			if err := tx.Model(&AgentSubUser{}).Where("agent_id = ?", agent.ID).Count(&currentCount).Error; err != nil {
				return err
			}
			if agent.MaxSubUsers > 0 && int(currentCount) >= agent.MaxSubUsers {
				return ErrAgentSubUserLimitExceeded
			}

			var existingUsernameCount int64
			if err := tx.Unscoped().Model(&User{}).Where("username = ?", username).Count(&existingUsernameCount).Error; err != nil {
				return err
			}
			if existingUsernameCount > 0 {
				return errAgentSubUserUsernameTaken
			}

			tplID := params.PricingTemplateID
			if tplID == 0 {
				tplID = agent.DefaultTemplateID
			}
			if tplID > 0 {
				var tplCount int64
				if err := tx.Model(&AgentPricingTemplate{}).Where("id = ? AND agent_id = ?", tplID, agent.ID).Count(&tplCount).Error; err != nil {
					return err
				}
				if tplCount == 0 {
					return ErrAgentPricingTemplateNotFound
				}
			}

			var agentUser User
			transferAmount := params.InitialTransferQuota
			if transferAmount > 0 {
				if err := lockForUpdate(tx).Where("id = ?", agent.UserID).First(&agentUser).Error; err != nil {
					return err
				}
				if int64(agentUser.Quota) < transferAmount {
					if params.AllowZeroIfLowFund {
						transferAmount = 0
					} else {
						return ErrAgentInsufficientBalance
					}
				}
			}

			userGroup := agent.DefaultSubUserGroup
			if userGroup == "" {
				userGroup = "default"
			}
			createdUser = User{
				Username:    username,
				Password:    params.Password,
				Email:       email,
				DisplayName: displayName,
				Role:        common.RoleCommonUser,
				Status:      common.UserStatusEnabled,
				Group:       userGroup,
				Quota:       int(transferAmount), // Strictly zero platform bonus; only funded from agent wallet.
				InviterId:   0,
				AffCode:     common.GetRandomString(4),
			}
			if err := createdUser.prepareForInsert(tx); err != nil {
				return err
			}
			createdUser.SetSetting(dto.UserSetting{})
			if err := tx.Create(&createdUser).Error; err != nil {
				return err
			}

			createdSub = AgentSubUser{
				AgentID:           agent.ID,
				UserID:            createdUser.Id,
				Status:            AgentSubUserStatusActive,
				Source:            source,
				PricingTemplateID: tplID,
				AllowedModels:     normalizedModels,
				AllowedGroups:     normalizedGroups,
				DailyQuotaLimit:   params.DailyQuotaLimit,
				TotalQuotaLimit:   params.TotalQuotaLimit,
				Remark:            strings.TrimSpace(params.Remark),
				CreatedAt:         now,
				UpdatedAt:         now,
			}
			if err := tx.Create(&createdSub).Error; err != nil {
				return err
			}

			if params.OAuthBinding != nil {
				binding := UserOAuthBinding{
					UserId:         createdUser.Id,
					ProviderId:     params.OAuthBinding.ProviderId,
					ProviderUserId: strings.TrimSpace(params.OAuthBinding.ProviderUserId),
				}
				var existingBindingCount int64
				if err := tx.Model(&UserOAuthBinding{}).
					Where("provider_id = ? AND provider_user_id = ?", binding.ProviderId, binding.ProviderUserId).
					Count(&existingBindingCount).Error; err != nil {
					return err
				}
				if existingBindingCount > 0 {
					return ErrExternalIdentityAlreadyClaimed
				}
				if err := CreateUserOAuthBindingWithTx(tx, &binding); err != nil {
					if errors.Is(err, gorm.ErrDuplicatedKey) || isDuplicateConstraintError(err) {
						return ErrExternalIdentityAlreadyClaimed
					}
					return err
				}
			}

			if transferAmount > 0 {
				agentBefore := int64(agentUser.Quota)
				agentAfter := agentBefore - transferAmount
				if err := tx.Model(&User{}).Where("id = ?", agent.UserID).Update("quota", agentAfter).Error; err != nil {
					return err
				}
				idemKey := explicitIdemKey
				if idemKey == "" {
					idemKey = fmt.Sprintf("sub_init:%d:%d", agent.ID, createdUser.Id)
				}
				ledger := AgentLedger{
					IdempotencyKey:   idemKey,
					AgentID:          agent.ID,
					SubUserID:        createdUser.Id,
					Type:             ledgerType,
					Amount:           transferAmount,
					AgentQuotaBefore: agentBefore,
					AgentQuotaAfter:  agentAfter,
					SubQuotaBefore:   0,
					SubQuotaAfter:    transferAmount,
					OperatorUserID:   params.OperatorUserID,
					OperatorRole:     defaultOperatorRole(params.OperatorRole),
					RefID:            fmt.Sprintf("sub:%d", createdUser.Id),
					Remark:           strings.TrimSpace(params.Remark),
					CreatedAt:        now,
				}
				if err := tx.Create(&ledger).Error; err != nil {
					return errAgentLedgerCreateFailed{cause: err}
				}
				createdLedger = &ledger
				actualTransferred = transferAmount
			}
			return nil
		})
	})
	if err != nil {
		if errors.Is(err, errAgentSubUserUsernameTaken) {
			return nil, nil, nil, common.NewMessage("Username already exists or has been deleted")
		}
		var createErr errAgentLedgerCreateFailed
		if errors.As(err, &createErr) && explicitIdemKey != "" {
			var existing AgentLedger
			if lookupErr := DB.Where("idempotency_key = ?", explicitIdemKey).First(&existing).Error; lookupErr == nil {
				return nil, nil, nil, ErrAgentIdempotencyConflict
			}
			return nil, nil, nil, createErr.cause
		}
		return nil, nil, nil, err
	}

	initAgentUserSidebarConfig(&createdUser)
	_ = updateUserCache(createdUser)
	if actualTransferred > 0 {
		SyncAgentUserQuotaCacheDelta(agentUserID, -actualTransferred)
	}
	return &createdUser, &createdSub, createdLedger, nil
}

type CreateAgentOAuthSubUserParams struct {
	AgentID              int64
	ProviderID           int
	ProviderSlug         string
	ProviderName         string
	ProviderUserID       string
	DisplayName          string
	Email                string
	PricingTemplateID    int64
	InitialTransferQuota int64
}

// CreateAgentOAuthSubUserTx creates a passwordless sub-user bound to a custom
// OAuth provider in a single transaction with zero platform signup gift and
// bounded random-suffix retry on concurrent username collision.
func CreateAgentOAuthSubUserTx(params CreateAgentOAuthSubUserParams) (*User, *AgentSubUser, *AgentLedger, error) {
	prefix := sanitizeOAuthUsernamePrefix(params.ProviderSlug)
	displayName := strings.TrimSpace(params.DisplayName)
	if displayName == "" {
		name := strings.TrimSpace(params.ProviderName)
		if name == "" {
			name = "OAuth"
		}
		displayName = name + " User"
	}
	if runes := []rune(displayName); len(runes) > 20 {
		displayName = string(runes[:20])
	}

	idemDigest := common.GenerateHMACWithKey([]byte("agent-oauth-reg"), fmt.Sprintf("%d:%s", params.ProviderID, params.ProviderUserID))
	if len(idemDigest) > 24 {
		idemDigest = idemDigest[:24]
	}
	idemKey := fmt.Sprintf("oauth_reg:%d:%s", params.AgentID, idemDigest)

	const maxUsernameAttempts = 5
	for attempt := range maxUsernameAttempts {
		candidate := buildOAuthSubUsername(prefix, GetMaxUserId()+1, attempt)
		user, sub, ledger, err := CreateAgentSubUserTx(CreateAgentSubUserParams{
			AgentID:              params.AgentID,
			Username:             candidate,
			DisplayName:          displayName,
			Password:             "",
			AllowEmptyPassword:   true,
			RequireSelfRegister:  true,
			Email:                params.Email,
			Source:               AgentSubUserSourceSelfRegister,
			PricingTemplateID:    params.PricingTemplateID,
			InitialTransferQuota: params.InitialTransferQuota,
			TransferLedgerType:   AgentLedgerTypeRegisterBonus,
			AllowZeroIfLowFund:   true,
			IdempotencyKey:       idemKey,
			OperatorUserID:       0,
			OperatorRole:         "system",
			Remark:               "OAuth self-registered on agent subdomain",
			OAuthBinding: &UserOAuthBinding{
				ProviderId:     params.ProviderID,
				ProviderUserId: params.ProviderUserID,
			},
		})
		if err == nil {
			return user, sub, ledger, nil
		}
		if attempt < maxUsernameAttempts-1 && isUsernameCollisionError(err) {
			continue
		}
		return nil, nil, nil, err
	}
	return nil, nil, nil, common.NewMessage("Username already exists or has been deleted")
}

func sanitizeOAuthUsernamePrefix(slug string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(slug)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
		if b.Len() >= 10 {
			break
		}
	}
	if b.Len() == 0 {
		return "oauth_"
	}
	return b.String() + "_"
}

func buildOAuthSubUsername(prefix string, nextID int, attempt int) string {
	if attempt == 0 {
		candidate := fmt.Sprintf("%s%d", prefix, nextID)
		if len(candidate) <= UserNameMaxLength {
			return candidate
		}
	}
	suffixLen := min(6, max(4, UserNameMaxLength-len(prefix)))
	candidate := prefix + strings.ToLower(common.GetRandomString(suffixLen))
	if len(candidate) > UserNameMaxLength {
		return candidate[:UserNameMaxLength]
	}
	return candidate
}

func isUsernameCollisionError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, errAgentSubUserUsernameTaken) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "Username already exists or has been deleted") ||
		(isDuplicateConstraintError(err) && strings.Contains(strings.ToLower(msg), "username"))
}

func isDuplicateConstraintError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint") ||
		strings.Contains(msg, "duplicate key") ||
		strings.Contains(msg, "duplicate entry")
}

type UpdateAgentSubUserParams struct {
	Status            *int
	PricingTemplateID *int64
	AllowedModels     *[]string
	AllowedGroups     *[]string
	DailyQuotaLimit   *int64
	TotalQuotaLimit   *int64
	Remark            *string
}

func UpdateAgentSubUserTx(agentID int64, subUserID int, params UpdateAgentSubUserParams) (*AgentSubUser, *AgentSubUser, error) {
	var before AgentSubUser
	var after AgentSubUser
	now := common.GetTimestamp()
	revokeSessions := false

	err := DB.Transaction(func(tx *gorm.DB) error {
		// Lock agents first to check subset invariant cleanly and match global lock order.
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
		effModels, modelsRestricted, effGroups, groupsRestricted := ResolveEffectiveAgentWhitelist(chain)
		if err := lockForUpdate(tx).Where("agent_id = ? AND user_id = ?", agentID, subUserID).First(&before).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAgentSubUserNotFound
			}
			return err
		}
		after = before
		updates := map[string]any{"updated_at": now}
		if params.Status != nil {
			st := *params.Status
			if st != AgentSubUserStatusActive && st != AgentSubUserStatusDisabled {
				return common.NewMessage("Invalid sub-user status")
			}
			after.Status = st
			updates["status"] = st
			if st == AgentSubUserStatusDisabled && before.Status != AgentSubUserStatusDisabled {
				revokeSessions = true
			}
		}
		if params.PricingTemplateID != nil {
			tplID := *params.PricingTemplateID
			if tplID > 0 {
				var count int64
				if err := tx.Model(&AgentPricingTemplate{}).Where("id = ? AND agent_id = ?", tplID, agentID).Count(&count).Error; err != nil {
					return err
				}
				if count == 0 {
					return ErrAgentPricingTemplateNotFound
				}
			}
			after.PricingTemplateID = tplID
			updates["pricing_template_id"] = tplID
		}
		if params.AllowedModels != nil {
			norm := NormalizeStringList(*params.AllowedModels)
			if !IsSubsetOfPolicy(effModels, modelsRestricted, norm) {
				return ErrAgentSubUserWhitelistExceedsAgent
			}
			after.AllowedModels = norm
			updates["allowed_models"] = norm
		}
		if params.AllowedGroups != nil {
			norm := NormalizeStringList(*params.AllowedGroups)
			if !IsSubsetOfPolicy(effGroups, groupsRestricted, norm) {
				return ErrAgentSubUserWhitelistExceedsAgent
			}
			after.AllowedGroups = norm
			updates["allowed_groups"] = norm
		}
		if params.DailyQuotaLimit != nil {
			if *params.DailyQuotaLimit < 0 || *params.DailyQuotaLimit > common.MaxWalletQuota {
				return common.NewMessage("Invalid daily quota limit")
			}
			after.DailyQuotaLimit = *params.DailyQuotaLimit
			updates["daily_quota_limit"] = *params.DailyQuotaLimit
		}
		if params.TotalQuotaLimit != nil {
			if *params.TotalQuotaLimit < 0 || *params.TotalQuotaLimit > common.MaxWalletQuota {
				return common.NewMessage("Invalid total quota limit")
			}
			after.TotalQuotaLimit = *params.TotalQuotaLimit
			updates["total_quota_limit"] = *params.TotalQuotaLimit
		}
		if params.Remark != nil {
			after.Remark = strings.TrimSpace(*params.Remark)
			updates["remark"] = after.Remark
		}
		after.UpdatedAt = now
		return tx.Model(&AgentSubUser{}).Where("id = ?", before.ID).Updates(updates).Error
	})
	if err != nil {
		return nil, nil, err
	}
	if revokeSessions {
		_, _ = RevokeAllUserSessions(subUserID, "agent_sub_user_disabled")
		_ = InvalidateUserTokensCache(subUserID)
	}
	return &before, &after, nil
}

// ResetAgentSubUserPassword updates a sub-user's password, bumps auth_version,
// publishes the auth cache, and revokes all active browser sessions.
func ResetAgentSubUserPassword(agentID int64, subUserID int, newPassword string) error {
	if len(newPassword) < 8 {
		return common.NewMessage("Password must be at least 8 characters")
	}
	hashedPassword, err := common.HashAccountPassword(newPassword)
	if err != nil {
		return err
	}
	err = DB.Transaction(func(tx *gorm.DB) error {
		var sub AgentSubUser
		if err := lockForUpdate(tx).Where("agent_id = ? AND user_id = ?", agentID, subUserID).First(&sub).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAgentSubUserNotFound
			}
			return err
		}
		if _, err := IncrementUserAuthVersionWithTx(tx, subUserID); err != nil {
			return err
		}
		return tx.Model(&User{}).Where("id = ?", subUserID).Update("password", hashedPassword).Error
	})
	if err != nil {
		return err
	}
	if err := PublishUserAuthCache(subUserID); err != nil {
		common.SysError(common.LogText("failed to publish user auth cache for sub-user %d: %v", subUserID, err))
	}
	_, err = RevokeAllUserSessions(subUserID, "agent_password_reset")
	return err
}
