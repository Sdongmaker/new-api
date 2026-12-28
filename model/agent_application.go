package model

import (
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const (
	AgentApplicationStatusPending   = "pending"
	AgentApplicationStatusApproved  = "approved"
	AgentApplicationStatusRejected  = "rejected"
	AgentApplicationStatusWithdrawn = "withdrawn"

	AvailabilityReasonAvailable      = "AVAILABLE"
	AvailabilityReasonInvalid        = "INVALID"
	AvailabilityReasonReserved       = "RESERVED"
	AvailabilityReasonTakenByAgent   = "TAKEN_BY_AGENT"
	AvailabilityReasonTakenByPending = "TAKEN_BY_PENDING_APPLICATION"
)

var (
	ErrAgentApplicationDisabled         = errors.New("agent self-application is disabled")
	ErrAgentApplicationNotFound         = errors.New("agent application not found")
	ErrAgentApplicationAlreadyProcessed = errors.New("agent application has already been processed")
	ErrAgentApplicationPendingExists    = errors.New("a pending agent application already exists")
	ErrAgentApplicationInCooldown       = errors.New("agent application is in rejection cooldown")
	ErrAgentApplicationMinQuotaNotMet   = errors.New("account balance does not meet minimum requirement")
	ErrAgentApplicationMinUsedNotMet    = errors.New("historical usage does not meet minimum requirement")
	ErrAgentApplicationEmailRequired    = errors.New("verified email is required to apply")
	ErrAgentAbandonOrdersNotAllowed     = errors.New("account is not eligible to abandon pending orders for agent application")
	ErrAgentPrefixPendingConflict       = errors.New("subdomain prefix is already taken by a pending application")
	ErrAgentNamePendingConflict         = errors.New("agent name is already taken by a pending application")
	ErrAgentBrandNamePendingConflict    = errors.New("brand name is already taken by a pending application")
)

type AgentApplication struct {
	ID               int64  `json:"id" gorm:"primaryKey"`
	UserID           int    `json:"user_id" gorm:"not null;index:idx_aapp_user_status,priority:1;index:idx_aapp_user_created,priority:1"`
	Status           string `json:"status" gorm:"type:varchar(16);not null;default:'pending';index:idx_aapp_status_created,priority:1;index:idx_aapp_user_status,priority:2"`
	DesiredName      string `json:"desired_name" gorm:"type:varchar(64);not null"`
	DesiredBrandName string `json:"desired_brand_name" gorm:"type:varchar(64);not null;default:''"`
	DesiredPrefix    string `json:"desired_prefix" gorm:"type:varchar(32);not null;index"`
	DesiredLogoURL   string `json:"desired_logo_url" gorm:"type:varchar(512);not null;default:''"`
	ContactInfo      string `json:"contact_info" gorm:"type:varchar(255);not null"`
	ApplyReason      string `json:"apply_reason" gorm:"type:text"`
	ReviewerUserID   int    `json:"reviewer_user_id,omitempty" gorm:"not null;default:0"`
	ReviewRemark     string `json:"review_remark" gorm:"type:varchar(255);not null;default:''"`
	ApprovedAgentID  int64  `json:"approved_agent_id" gorm:"not null;default:0"`
	ReviewedAt       int64  `json:"reviewed_at" gorm:"type:bigint;not null;default:0"`
	CreatedAt        int64  `json:"created_at" gorm:"type:bigint;not null;index:idx_aapp_status_created,priority:2;index:idx_aapp_user_created,priority:2"`
	UpdatedAt        int64  `json:"updated_at" gorm:"type:bigint;not null"`
}

func (AgentApplication) TableName() string {
	return "agent_applications"
}

type AgentApplicationEligibility struct {
	Enabled                       bool     `json:"enabled"`
	Eligible                      bool     `json:"eligible"`
	ReasonCode                    string   `json:"reason_code,omitempty"`
	Reason                        string   `json:"reason,omitempty"`
	CooldownUntil                 int64    `json:"cooldown_until,omitempty"`
	PendingApplicationID          int64    `json:"pending_application_id,omitempty"`
	PendingOrdersBlockingUntil    int64    `json:"pending_orders_blocking_until,omitempty"`
	PendingTopUpCount             int      `json:"pending_top_up_count,omitempty"`
	PendingSubscriptionOrderCount int      `json:"pending_subscription_order_count,omitempty"`
	CanAbandonPendingOrders       bool     `json:"can_abandon_pending_orders,omitempty"`
	RootDomain                    string   `json:"root_domain"`
	ReservedPrefixes              []string `json:"reserved_prefixes"`
	CooldownHours                 int      `json:"cooldown_hours"`
	MinQuota                      int64    `json:"min_quota"`
	MinUsedQuota                  int64    `json:"min_used_quota"`
	RequireEmail                  bool     `json:"require_email"`
}

type AbandonPendingOrdersResult struct {
	ExpiredTopUps             int64
	ExpiredSubscriptionOrders int64
	TopUpTradeNos             []string
	SubscriptionOrderTradeNos []string
}

type AgentApplicationConflicts struct {
	Prefix    bool `json:"prefix"`
	Name      bool `json:"name"`
	BrandName bool `json:"brand_name"`
}

type FieldAvailabilityResult struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason"`
	Message   string `json:"message,omitempty"`
}

type AgentApplicationAvailability struct {
	Prefix    *FieldAvailabilityResult `json:"prefix,omitempty"`
	Name      *FieldAvailabilityResult `json:"name,omitempty"`
	BrandName *FieldAvailabilityResult `json:"brand_name,omitempty"`
}

type CheckAgentApplicationAvailabilityParams struct {
	Prefix    string
	Name      string
	BrandName string
}

type AgentApplicationRow struct {
	AgentApplication
	Username             string                     `json:"username"`
	DisplayName          string                     `json:"display_name"`
	Email                string                     `json:"email"`
	UserQuota            int64                      `json:"user_quota"`
	UserUsedQuota        int64                      `json:"user_used_quota"`
	UserStatus           int                        `json:"user_status"`
	ReviewerUsername     string                     `json:"reviewer_username,omitempty"`
	ApprovedAgentCode    string                     `json:"approved_agent_code"`
	ApprovedSubdomainURL string                     `json:"approved_subdomain_url"`
	CooldownUntil        int64                      `json:"cooldown_until,omitempty"`
	Conflicts            *AgentApplicationConflicts `json:"conflicts,omitempty"`
}

type AgentApplicationListFilter struct {
	Status  string
	Keyword string
}

func evaluateApplicationThresholds(user *User) (string, string, error) {
	minQuota := agent_setting.ApplyMinQuota()
	if minQuota > 0 && int64(user.Quota) < minQuota {
		return "MIN_QUOTA_NOT_MET", "Account balance does not meet the minimum requirement for agent application", ErrAgentApplicationMinQuotaNotMet
	}
	minUsed := agent_setting.ApplyMinUsedQuota()
	if minUsed > 0 && int64(user.UsedQuota) < minUsed {
		return "MIN_USED_QUOTA_NOT_MET", "Historical usage does not meet the minimum requirement for agent application", ErrAgentApplicationMinUsedNotMet
	}
	if agent_setting.ApplyRequireEmail() && strings.TrimSpace(user.Email) == "" {
		return "EMAIL_REQUIRED", "Please bind an email address to your account before applying", ErrAgentApplicationEmailRequired
	}
	return "", "", nil
}

func checkRejectionCooldownTx(tx *gorm.DB, userID int, now int64) (int64, error) {
	cooldownHours := agent_setting.ApplyCooldownHours()
	if cooldownHours <= 0 {
		return 0, nil
	}
	var latestRejected AgentApplication
	err := tx.Where("user_id = ? AND status = ?", userID, AgentApplicationStatusRejected).
		Order("reviewed_at desc, id desc").
		First(&latestRejected).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, nil
		}
		return 0, err
	}
	if latestRejected.ReviewedAt <= 0 {
		return 0, nil
	}
	cooldownUntil := latestRejected.ReviewedAt + int64(cooldownHours)*3600
	if now < cooldownUntil {
		return cooldownUntil, nil
	}
	return 0, nil
}

// CheckAgentApplicationEligibility inspects whether userID can submit a new
// self-service agent application and returns detailed UI guidance.
func CheckAgentApplicationEligibility(userID int) (*AgentApplicationEligibility, error) {
	_, _, mergedReserved := agent_setting.GetReservedPrefixes()
	res := &AgentApplicationEligibility{
		Enabled:          agent_setting.IsSelfApplyEnabled(),
		Eligible:         false,
		RootDomain:       agent_setting.RootDomain(),
		ReservedPrefixes: mergedReserved,
		CooldownHours:    agent_setting.ApplyCooldownHours(),
		MinQuota:         agent_setting.ApplyMinQuota(),
		MinUsedQuota:     agent_setting.ApplyMinUsedQuota(),
		RequireEmail:     agent_setting.ApplyRequireEmail(),
	}
	if !res.Enabled {
		res.ReasonCode = "SELF_APPLY_DISABLED"
		res.Reason = "Agent self-application is currently disabled"
		return res, nil
	}
	if userID <= 0 {
		res.ReasonCode = "USER_INVALID"
		res.Reason = "Account is not eligible to apply"
		return res, nil
	}

	var user User
	if err := DB.Where("id = ?", userID).First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			res.ReasonCode = "USER_INVALID"
			res.Reason = "Account is not eligible to apply"
			return res, nil
		}
		return nil, err
	}
	if user.Status != common.UserStatusEnabled {
		res.ReasonCode = "USER_DISABLED"
		res.Reason = "Account is not active"
		return res, nil
	}
	if user.Role != common.RoleCommonUser {
		res.ReasonCode = "ROLE_NOT_ELIGIBLE"
		res.Reason = "Only regular accounts can apply to become an agent"
		return res, nil
	}

	isAgent, isSubUser, err := IsUserAgentOrSubUser(userID)
	if err != nil {
		return nil, err
	}
	if isAgent {
		res.ReasonCode = "ALREADY_AGENT"
		res.Reason = "User is already an agent"
		return res, nil
	}
	if isSubUser {
		res.ReasonCode = "IS_SUB_USER"
		res.Reason = "Agent sub-users cannot apply to become an agent"
		return res, nil
	}

	var pending AgentApplication
	if err := DB.Where("user_id = ? AND status = ?", userID, AgentApplicationStatusPending).
		Order("id desc").
		First(&pending).Error; err == nil {
		res.ReasonCode = "PENDING_APPLICATION_EXISTS"
		res.Reason = "You already have a pending agent application"
		res.PendingApplicationID = pending.ID
		return res, nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	now := common.GetTimestamp()
	cooldownUntil, err := checkRejectionCooldownTx(DB, userID, now)
	if err != nil {
		return nil, err
	}
	if cooldownUntil > 0 {
		res.ReasonCode = "REJECT_COOLDOWN"
		res.Reason = "Please wait until the rejection cooldown ends before reapplying"
		res.CooldownUntil = cooldownUntil
		return res, nil
	}

	if err := checkExistingUserNonPendingEligibilityTx(DB, &user, now); err != nil {
		switch {
		case errors.Is(err, ErrAgentUserNegativeQuota):
			res.ReasonCode = "NEGATIVE_QUOTA"
			res.Reason = "Account has a negative wallet balance"
		case errors.Is(err, ErrAgentUserHasActiveSubscription):
			res.ReasonCode = "ACTIVE_SUBSCRIPTION"
			res.Reason = "Accounts with an active platform subscription cannot become an agent"
		case errors.Is(err, ErrAgentUserHasPendingTask):
			res.ReasonCode = "PENDING_ASYNC_TASK"
			res.Reason = "Please wait for your in-progress async tasks to finish before applying"
		case errors.Is(err, ErrAgentAlreadyExists):
			res.ReasonCode = "ALREADY_AGENT"
			res.Reason = "User is already an agent"
		default:
			res.ReasonCode = "USER_INVALID"
			res.Reason = "Account is not eligible to apply"
		}
		return res, nil
	}

	if code, msg, threshErr := evaluateApplicationThresholds(&user); threshErr != nil {
		res.ReasonCode = code
		res.Reason = msg
		return res, nil
	}

	pendingSummary, err := inspectUserActivePendingOrdersTx(DB, user.Id, now)
	if err != nil {
		return nil, err
	}
	if pendingSummary.ActiveTopUpCount > 0 {
		res.ReasonCode = "PENDING_TOP_UP"
		res.Reason = "You have recent unpaid top-up orders. Wait for them to expire automatically, or abandon unpaid orders below if you have not paid."
		res.PendingTopUpCount = pendingSummary.ActiveTopUpCount
		res.PendingSubscriptionOrderCount = pendingSummary.ActiveSubscriptionOrderCount
		res.PendingOrdersBlockingUntil = pendingSummary.BlockingUntil
		res.CanAbandonPendingOrders = true
		return res, nil
	}
	if pendingSummary.ActiveSubscriptionOrderCount > 0 {
		res.ReasonCode = "PENDING_SUBSCRIPTION_ORDER"
		res.Reason = "You have recent unpaid subscription orders. Wait for them to expire automatically, or abandon unpaid orders below if you have not paid."
		res.PendingTopUpCount = pendingSummary.ActiveTopUpCount
		res.PendingSubscriptionOrderCount = pendingSummary.ActiveSubscriptionOrderCount
		res.PendingOrdersBlockingUntil = pendingSummary.BlockingUntil
		res.CanAbandonPendingOrders = true
		return res, nil
	}

	res.Eligible = true
	return res, nil
}

// AbandonAgentApplicationPendingOrdersTx atomically transitions all currently
// pending subscription and top-up orders belonging to userID to expired status
// so the user can proceed with self-service agent application.
//
// Lock ordering: never locks users across order updates, and expires
// subscription_orders and top_ups in separate single-table transactions using
// FOR UPDATE ordered by id asc. This eliminates AB-BA deadlocks with payment
// completion webhooks (which lock orders -> users) and ensures audited trade_no
// lists reflect only rows actually locked while still pending and transitioned.
func AbandonAgentApplicationPendingOrdersTx(userID int) (*AbandonPendingOrdersResult, error) {
	if !agent_setting.IsSelfApplyEnabled() {
		return nil, ErrAgentApplicationDisabled
	}
	if userID <= 0 {
		return nil, ErrAgentAbandonOrdersNotAllowed
	}

	var user User
	if err := DB.Select("id, role, status").Where("id = ?", userID).First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAgentAbandonOrdersNotAllowed
		}
		return nil, err
	}
	if user.Status != common.UserStatusEnabled || user.Role != common.RoleCommonUser {
		return nil, ErrAgentAbandonOrdersNotAllowed
	}
	isAgent, isSubUser, err := IsUserAgentOrSubUser(userID)
	if err != nil {
		return nil, err
	}
	if isAgent || isSubUser {
		return nil, ErrAgentAbandonOrdersNotAllowed
	}

	result := &AbandonPendingOrdersResult{}

	if DB.Migrator().HasTable(&SubscriptionOrder{}) {
		if err := DB.Transaction(func(tx *gorm.DB) error {
			var locked []SubscriptionOrder
			if err := lockForUpdate(tx).
				Select("id, trade_no, status").
				Where("user_id = ? AND status = ?", userID, common.TopUpStatusPending).
				Order("id asc").
				Find(&locked).Error; err != nil {
				return err
			}
			ids := make([]int, 0, len(locked))
			tradeNos := make([]string, 0, len(locked))
			for _, row := range locked {
				if row.Status != common.TopUpStatusPending {
					continue
				}
				ids = append(ids, row.Id)
				if row.TradeNo != "" {
					tradeNos = append(tradeNos, row.TradeNo)
				}
			}
			var affected int64
			for chunk := range slices.Chunk(ids, 500) {
				res := tx.Model(&SubscriptionOrder{}).
					Where("id IN ? AND user_id = ? AND status = ?", chunk, userID, common.TopUpStatusPending).
					Update("status", common.TopUpStatusExpired)
				if res.Error != nil {
					return res.Error
				}
				affected += res.RowsAffected
			}
			result.ExpiredSubscriptionOrders = affected
			result.SubscriptionOrderTradeNos = tradeNos
			return nil
		}); err != nil {
			return nil, err
		}
	}

	if DB.Migrator().HasTable(&TopUp{}) {
		if err := DB.Transaction(func(tx *gorm.DB) error {
			var locked []TopUp
			if err := lockForUpdate(tx).
				Select("id, trade_no, status").
				Where("user_id = ? AND status = ?", userID, common.TopUpStatusPending).
				Order("id asc").
				Find(&locked).Error; err != nil {
				return err
			}
			ids := make([]int, 0, len(locked))
			tradeNos := make([]string, 0, len(locked))
			for _, row := range locked {
				if row.Status != common.TopUpStatusPending {
					continue
				}
				ids = append(ids, row.Id)
				if row.TradeNo != "" {
					tradeNos = append(tradeNos, row.TradeNo)
				}
			}
			var affected int64
			for chunk := range slices.Chunk(ids, 500) {
				res := tx.Model(&TopUp{}).
					Where("id IN ? AND user_id = ? AND status = ?", chunk, userID, common.TopUpStatusPending).
					Update("status", common.TopUpStatusExpired)
				if res.Error != nil {
					return res.Error
				}
				affected += res.RowsAffected
			}
			result.ExpiredTopUps = affected
			result.TopUpTradeNos = tradeNos
			return nil
		}); err != nil {
			return nil, err
		}
	}

	return result, nil
}

type SubmitAgentApplicationParams struct {
	UserID           int
	DesiredName      string
	DesiredBrandName string
	DesiredPrefix    string
	DesiredLogoURL   string
	ContactInfo      string
	ApplyReason      string
}

func checkPendingApplicationPrefixConflictTx(tx *gorm.DB, prefix string, excludeAppID int64) error {
	norm := normalizeAgentUniqueText(prefix)
	if norm == "" {
		return nil
	}
	var count int64
	q := tx.Model(&AgentApplication{}).Where("status = ? AND LOWER(desired_prefix) = ?", AgentApplicationStatusPending, norm)
	if excludeAppID > 0 {
		q = q.Where("id <> ?", excludeAppID)
	}
	if err := q.Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return ErrAgentPrefixPendingConflict
	}
	return nil
}

func checkPendingApplicationNameConflictTx(tx *gorm.DB, name string, excludeAppID int64) error {
	norm := normalizeAgentUniqueText(name)
	if norm == "" {
		return nil
	}
	var count int64
	q := tx.Model(&AgentApplication{}).Where("status = ? AND LOWER(desired_name) = ?", AgentApplicationStatusPending, norm)
	if excludeAppID > 0 {
		q = q.Where("id <> ?", excludeAppID)
	}
	if err := q.Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return ErrAgentNamePendingConflict
	}
	return nil
}

func checkPendingApplicationBrandNameConflictTx(tx *gorm.DB, effectiveBrand string, excludeAppID int64) error {
	norm := normalizeAgentUniqueText(effectiveBrand)
	if norm == "" {
		return nil
	}
	var count int64
	q := tx.Model(&AgentApplication{}).Where(
		"status = ? AND LOWER(CASE WHEN desired_brand_name <> '' THEN desired_brand_name ELSE desired_name END) = ?",
		AgentApplicationStatusPending,
		norm,
	)
	if excludeAppID > 0 {
		q = q.Where("id <> ?", excludeAppID)
	}
	if err := q.Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return ErrAgentBrandNamePendingConflict
	}
	return nil
}

// CheckAgentApplicationProbeEligibility verifies that userID is an active
// regular non-agent/non-sub-user account that meets configured self-apply
// thresholds before allowing availability probing.
func CheckAgentApplicationProbeEligibility(userID int) error {
	if !agent_setting.IsSelfApplyEnabled() {
		return ErrAgentApplicationDisabled
	}
	if userID <= 0 {
		return ErrAgentInvalidUser
	}
	var user User
	if err := DB.Where("id = ?", userID).First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrAgentInvalidUser
		}
		return err
	}
	if user.Status != common.UserStatusEnabled || user.Role != common.RoleCommonUser {
		return ErrAgentInvalidUser
	}
	isAgent, isSubUser, err := IsUserAgentOrSubUser(userID)
	if err != nil {
		return err
	}
	if isAgent || isSubUser {
		return ErrAgentInvalidUser
	}
	if _, _, threshErr := evaluateApplicationThresholds(&user); threshErr != nil {
		return threshErr
	}
	return nil
}

// CheckAgentApplicationAvailability checks non-empty prefix, name, and
// brand_name parameters against validation/reserved lists, existing agents, and
// pending applications without disclosing owner or applicant metadata.
func CheckAgentApplicationAvailability(params CheckAgentApplicationAvailabilityParams) (*AgentApplicationAvailability, error) {
	result := &AgentApplicationAvailability{}

	if rawPrefix := strings.TrimSpace(params.Prefix); rawPrefix != "" {
		prefix, err := agent_setting.ValidateSubdomainPrefix(rawPrefix)
		switch {
		case errors.Is(err, agent_setting.ErrReservedSubdomainPrefix):
			result.Prefix = &FieldAvailabilityResult{
				Available: false,
				Reason:    AvailabilityReasonReserved,
				Message:   "Subdomain prefix is reserved",
			}
		case err != nil:
			result.Prefix = &FieldAvailabilityResult{
				Available: false,
				Reason:    AvailabilityReasonInvalid,
				Message:   "Invalid subdomain prefix",
			}
		default:
			var agentCount int64
			if err := DB.Model(&Agent{}).Where("subdomain_prefix = ?", prefix).Count(&agentCount).Error; err != nil {
				return nil, err
			}
			if agentCount > 0 {
				result.Prefix = &FieldAvailabilityResult{
					Available: false,
					Reason:    AvailabilityReasonTakenByAgent,
					Message:   "Subdomain prefix is already in use",
				}
			} else if err := checkPendingApplicationPrefixConflictTx(DB, prefix, 0); errors.Is(err, ErrAgentPrefixPendingConflict) {
				result.Prefix = &FieldAvailabilityResult{
					Available: false,
					Reason:    AvailabilityReasonTakenByPending,
					Message:   "Subdomain prefix is already taken by a pending application",
				}
			} else if err != nil {
				return nil, err
			} else {
				result.Prefix = &FieldAvailabilityResult{
					Available: true,
					Reason:    AvailabilityReasonAvailable,
				}
			}
		}
	}

	if rawName := strings.TrimSpace(params.Name); rawName != "" {
		if utf8.RuneCountInString(rawName) > 64 {
			result.Name = &FieldAvailabilityResult{
				Available: false,
				Reason:    AvailabilityReasonInvalid,
				Message:   "Agent name exceeds the maximum allowed length",
			}
		} else if err := checkAgentNameConflictTx(DB, rawName, 0); errors.Is(err, ErrAgentNameTaken) {
			result.Name = &FieldAvailabilityResult{
				Available: false,
				Reason:    AvailabilityReasonTakenByAgent,
				Message:   "Agent name is already in use",
			}
		} else if err != nil {
			return nil, err
		} else if err := checkPendingApplicationNameConflictTx(DB, rawName, 0); errors.Is(err, ErrAgentNamePendingConflict) {
			result.Name = &FieldAvailabilityResult{
				Available: false,
				Reason:    AvailabilityReasonTakenByPending,
				Message:   "Agent name is already taken by a pending application",
			}
		} else if err != nil {
			return nil, err
		} else {
			result.Name = &FieldAvailabilityResult{
				Available: true,
				Reason:    AvailabilityReasonAvailable,
			}
		}
	}

	if rawBrand := strings.TrimSpace(params.BrandName); rawBrand != "" {
		if utf8.RuneCountInString(rawBrand) > 64 {
			result.BrandName = &FieldAvailabilityResult{
				Available: false,
				Reason:    AvailabilityReasonInvalid,
				Message:   "Brand name exceeds the maximum allowed length",
			}
		} else if err := checkAgentBrandNameConflictTx(DB, rawBrand, 0); errors.Is(err, ErrAgentBrandNameTaken) {
			result.BrandName = &FieldAvailabilityResult{
				Available: false,
				Reason:    AvailabilityReasonTakenByAgent,
				Message:   "Brand name is already in use",
			}
		} else if err != nil {
			return nil, err
		} else if err := checkPendingApplicationBrandNameConflictTx(DB, rawBrand, 0); errors.Is(err, ErrAgentBrandNamePendingConflict) {
			result.BrandName = &FieldAvailabilityResult{
				Available: false,
				Reason:    AvailabilityReasonTakenByPending,
				Message:   "Brand name is already taken by a pending application",
			}
		} else if err != nil {
			return nil, err
		} else {
			result.BrandName = &FieldAvailabilityResult{
				Available: true,
				Reason:    AvailabilityReasonAvailable,
			}
		}
	}

	return result, nil
}

// SubmitAgentApplicationTx atomically validates eligibility, cooldown, and
// multi-field conflict uniqueness against both active agents and pending
// applications under a user row lock.
func SubmitAgentApplicationTx(params SubmitAgentApplicationParams) (*AgentApplication, error) {
	if !agent_setting.IsSelfApplyEnabled() {
		return nil, ErrAgentApplicationDisabled
	}
	prefix, err := agent_setting.ValidateSubdomainPrefix(params.DesiredPrefix)
	if err != nil {
		return nil, err
	}
	desiredName := strings.TrimSpace(params.DesiredName)
	if desiredName == "" {
		return nil, newAgentValidationError("Desired agent name is required")
	}
	if utf8.RuneCountInString(desiredName) > 64 {
		return nil, newAgentValidationError("Agent name exceeds the maximum allowed length")
	}
	desiredBrandName := strings.TrimSpace(params.DesiredBrandName)
	if utf8.RuneCountInString(desiredBrandName) > 64 {
		return nil, newAgentValidationError("Brand name exceeds the maximum allowed length")
	}
	desiredLogoURL := strings.TrimSpace(params.DesiredLogoURL)
	if utf8.RuneCountInString(desiredLogoURL) > 512 {
		return nil, newAgentValidationError("Logo URL exceeds the maximum allowed length")
	}
	contactInfo := strings.TrimSpace(params.ContactInfo)
	if contactInfo == "" {
		return nil, newAgentValidationError("Contact info is required")
	}
	effectiveBrand := desiredBrandName
	if effectiveBrand == "" {
		effectiveBrand = desiredName
	}

	now := common.GetTimestamp()
	var created AgentApplication

	lockKeys := buildAgentUniquenessLockKeys(prefix, desiredName, effectiveBrand)
	err = withAgentUniquenessLockTx(lockKeys, func(tx *gorm.DB) error {
		// Lock users row to serialize concurrent submissions for the same user.
		var user User
		if err := lockForUpdate(tx).Where("id = ?", params.UserID).First(&user).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAgentInvalidUser
			}
			return err
		}

		if err := checkExistingUserAgentEligibilityTx(tx, &user, now); err != nil {
			return err
		}
		if _, _, threshErr := evaluateApplicationThresholds(&user); threshErr != nil {
			return threshErr
		}

		var pendingCount int64
		if err := tx.Model(&AgentApplication{}).
			Where("user_id = ? AND status = ?", params.UserID, AgentApplicationStatusPending).
			Count(&pendingCount).Error; err != nil {
			return err
		}
		if pendingCount > 0 {
			return ErrAgentApplicationPendingExists
		}

		cooldownUntil, err := checkRejectionCooldownTx(tx, params.UserID, now)
		if err != nil {
			return err
		}
		if cooldownUntil > 0 {
			return ErrAgentApplicationInCooldown
		}

		var prefixTakenCount int64
		if err := tx.Model(&Agent{}).Where("subdomain_prefix = ?", prefix).Count(&prefixTakenCount).Error; err != nil {
			return err
		}
		if prefixTakenCount > 0 {
			return ErrAgentSubdomainTaken
		}
		if err := checkPendingApplicationPrefixConflictTx(tx, prefix, 0); err != nil {
			return err
		}
		if err := checkAgentNameConflictTx(tx, desiredName, 0); err != nil {
			return err
		}
		if err := checkPendingApplicationNameConflictTx(tx, desiredName, 0); err != nil {
			return err
		}
		if err := checkAgentBrandNameConflictTx(tx, effectiveBrand, 0); err != nil {
			return err
		}
		if err := checkPendingApplicationBrandNameConflictTx(tx, effectiveBrand, 0); err != nil {
			return err
		}

		created = AgentApplication{
			UserID:           params.UserID,
			Status:           AgentApplicationStatusPending,
			DesiredName:      desiredName,
			DesiredBrandName: desiredBrandName,
			DesiredPrefix:    prefix,
			DesiredLogoURL:   desiredLogoURL,
			ContactInfo:      contactInfo,
			ApplyReason:      strings.TrimSpace(params.ApplyReason),
			CreatedAt:        now,
			UpdatedAt:        now,
		}
		return tx.Create(&created).Error
	})
	if err != nil {
		return nil, err
	}
	return &created, nil
}

// WithdrawAgentApplicationTx withdraws a user's own pending application.
// Strictly verifies ownership (user_id) to prevent IDOR.
func WithdrawAgentApplicationTx(applicationID int64, userID int) (*AgentApplication, *AgentApplication, error) {
	if applicationID <= 0 || userID <= 0 {
		return nil, nil, ErrAgentApplicationNotFound
	}
	now := common.GetTimestamp()
	var before, after AgentApplication

	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).Where("id = ?", applicationID).First(&before).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAgentApplicationNotFound
			}
			return err
		}
		if before.UserID != userID {
			return ErrAgentApplicationNotFound
		}
		if before.Status != AgentApplicationStatusPending {
			return ErrAgentApplicationAlreadyProcessed
		}
		after = before
		after.Status = AgentApplicationStatusWithdrawn
		after.UpdatedAt = now
		return tx.Model(&AgentApplication{}).
			Where("id = ? AND user_id = ? AND status = ?", applicationID, userID, AgentApplicationStatusPending).
			Updates(map[string]any{
				"status":     AgentApplicationStatusWithdrawn,
				"updated_at": now,
			}).Error
	})
	if err != nil {
		return nil, nil, err
	}
	return &before, &after, nil
}

// RejectAgentApplicationTx rejects a pending application with an optional remark.
func RejectAgentApplicationTx(applicationID int64, reviewerUserID int, reviewRemark string) (*AgentApplication, *AgentApplication, *User, error) {
	if applicationID <= 0 {
		return nil, nil, nil, ErrAgentApplicationNotFound
	}
	now := common.GetTimestamp()
	remark := strings.TrimSpace(reviewRemark)
	var before, after AgentApplication

	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).Where("id = ?", applicationID).First(&before).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAgentApplicationNotFound
			}
			return err
		}
		if before.Status != AgentApplicationStatusPending {
			return ErrAgentApplicationAlreadyProcessed
		}
		after = before
		after.Status = AgentApplicationStatusRejected
		after.ReviewerUserID = reviewerUserID
		after.ReviewRemark = remark
		after.ReviewedAt = now
		after.UpdatedAt = now
		return tx.Model(&AgentApplication{}).
			Where("id = ? AND status = ?", applicationID, AgentApplicationStatusPending).
			Updates(map[string]any{
				"status":           AgentApplicationStatusRejected,
				"reviewer_user_id": reviewerUserID,
				"review_remark":    remark,
				"reviewed_at":      now,
				"updated_at":       now,
			}).Error
	})
	if err != nil {
		return nil, nil, nil, err
	}
	var applicant *User
	if u, err := GetUserById(after.UserID, false); err == nil {
		applicant = u
	}
	return &before, &after, applicant, nil
}

type ApproveAgentApplicationParams struct {
	ApplicationID                 int64
	Name                          string
	SubdomainPrefix               string
	BrandName                     string
	LogoURL                       *string
	ValidateLogoURL               func(string) (string, error)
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
	Remark                        string
	ReviewRemark                  string
	InitialFundQuota              int64
	IdempotencyKey                string
	ReviewerUserID                int
	ReviewerRole                  string
}

type ApproveAgentApplicationResult struct {
	BeforeApplication *AgentApplication
	AfterApplication  *AgentApplication
	Agent             *Agent
	User              *User
	FundLedger        *AgentLedger
}

var minAgentWholesaleRatio = decimal.RequireFromString("0.000001")

// ApproveAgentApplicationTx atomically approves a pending application, provisions
// the agent (reusing CreateAgentTx accounting preconditions and init-balance ledger),
// optionally executes an initial platform_fund deposit, and records the approval.
// Global lock order: agent_applications -> users (strictly acyclic with agents -> users).
func ApproveAgentApplicationTx(params ApproveAgentApplicationParams) (*ApproveAgentApplicationResult, error) {
	if params.ApplicationID <= 0 {
		return nil, ErrAgentApplicationNotFound
	}
	prefix, err := agent_setting.ValidateSubdomainPrefix(params.SubdomainPrefix)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(params.Name)
	if name == "" {
		return nil, newAgentValidationError("Agent name is required")
	}
	ratio := params.DefaultWholesaleRatio
	if !params.DefaultWholesaleRatioExplicit && ratio.IsZero() {
		ratio = decimal.NewFromInt(1)
	}
	if ratio.LessThan(minAgentWholesaleRatio) || ratio.GreaterThan(decimal.NewFromInt(100)) {
		return nil, newAgentValidationError("Wholesale ratio must be between 0.000001 and 100")
	}
	if utf8.RuneCountInString(name) > 64 {
		return nil, newAgentValidationError("Agent name exceeds the maximum allowed length")
	}
	if params.LogoURL != nil && utf8.RuneCountInString(strings.TrimSpace(*params.LogoURL)) > 512 {
		return nil, newAgentValidationError("Logo URL exceeds the maximum allowed length")
	}
	if params.MaxSubUsers <= 0 {
		params.MaxSubUsers = 500
	}
	if params.MaxSubAgents != nil && *params.MaxSubAgents < 0 {
		return nil, newAgentValidationError("Max sub-agents cannot be negative")
	}
	allowCreateSubAgentVal := 0
	maxSubAgentsVal := 0
	if params.AllowCreateSubAgent != nil && *params.AllowCreateSubAgent != 0 {
		allowCreateSubAgentVal = 1
		if params.MaxSubAgents == nil || *params.MaxSubAgents == 0 {
			maxSubAgentsVal = DefaultMaxSubAgents
		} else {
			if *params.MaxSubAgents < 1 || *params.MaxSubAgents > MaxParentAssignedSubAgents {
				return nil, newAgentValidationError("Max sub-agents must be between 1 and 100")
			}
			maxSubAgentsVal = *params.MaxSubAgents
		}
	}
	if params.RegisterWelcomeQuota < 0 || params.RegisterWelcomeQuota > common.MaxWalletQuota {
		return nil, newAgentValidationError("Invalid register welcome quota")
	}
	if params.InitialFundQuota < 0 || params.InitialFundQuota > common.MaxWalletQuota {
		return nil, newAgentValidationError("Amount must be positive and within wallet quota limit")
	}
	var idemKey string
	if params.InitialFundQuota > 0 {
		idemKey, err = ValidateIdempotencyKey(params.IdempotencyKey)
		if err != nil {
			return nil, newAgentValidationError("Invalid idempotency key")
		}
	}
	defaultGroup := strings.TrimSpace(params.DefaultSubUserGroup)
	if defaultGroup == "" {
		defaultGroup = "default"
	}
	if utf8.RuneCountInString(defaultGroup) > 64 {
		return nil, newAgentValidationError("Default sub-user group exceeds the maximum allowed length")
	}
	normalizedGroups := NormalizeStringList(params.AllowedGroups)
	if len(normalizedGroups) > 0 && !slices.Contains(normalizedGroups, defaultGroup) {
		return nil, newAgentValidationError("Default sub-user group must be included in allowed groups")
	}
	requestedBrandName := strings.TrimSpace(params.BrandName)
	if utf8.RuneCountInString(requestedBrandName) > 64 {
		return nil, newAgentValidationError("Brand name exceeds the maximum allowed length")
	}

	var probeApp AgentApplication
	if err := DB.Select("id, desired_brand_name").Where("id = ?", params.ApplicationID).First(&probeApp).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAgentApplicationNotFound
		}
		return nil, err
	}
	probeBrandName := requestedBrandName
	if probeBrandName == "" {
		probeBrandName = strings.TrimSpace(probeApp.DesiredBrandName)
	}
	if probeBrandName == "" {
		probeBrandName = name
	}

	now := common.GetTimestamp()
	var beforeApp, afterApp AgentApplication
	var createdAgent *Agent
	var targetUser User
	var fundLedger *AgentLedger
	var fundDelta int64

	lockKeys := buildAgentUniquenessLockKeys(prefix, name, probeBrandName)
	err = withAgentUniquenessLockTx(lockKeys, func(tx *gorm.DB) error {
		// 1. Lock agent_applications row first (strictly precedes users/agents locks).
		if err := lockForUpdate(tx).Where("id = ?", params.ApplicationID).First(&beforeApp).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAgentApplicationNotFound
			}
			return err
		}
		if beforeApp.Status != AgentApplicationStatusPending {
			return ErrAgentApplicationAlreadyProcessed
		}

		brandName := requestedBrandName
		if brandName == "" {
			brandName = strings.TrimSpace(beforeApp.DesiredBrandName)
		}
		if brandName == "" {
			brandName = name
		}
		logoURL := strings.TrimSpace(beforeApp.DesiredLogoURL)
		if params.LogoURL != nil {
			logoURL = strings.TrimSpace(*params.LogoURL)
		} else if logoURL != "" && params.ValidateLogoURL != nil {
			validatedLogo, valErr := params.ValidateLogoURL(logoURL)
			if valErr != nil {
				return newAgentValidationError(valErr.Error())
			}
			logoURL = validatedLogo
		}
		if utf8.RuneCountInString(logoURL) > 512 {
			return newAgentValidationError("Logo URL exceeds the maximum allowed length")
		}

		// 2. Lock applicant user row and enforce the exact CreateAgentTx preconditions.
		if err := lockForUpdate(tx).Where("id = ?", beforeApp.UserID).First(&targetUser).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAgentInvalidUser
			}
			return err
		}
		if err := checkExistingUserAgentEligibilityTx(tx, &targetUser, now); err != nil {
			return err
		}
		if err := expireStaleUserPendingOrdersTx(tx, targetUser.Id, now); err != nil {
			return err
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

		if params.InitialFundQuota > 0 {
			var existingLedger AgentLedger
			if err := tx.Where("idempotency_key = ?", idemKey).First(&existingLedger).Error; err == nil {
				return ErrAgentIdempotencyConflict
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			if int64(targetUser.Quota) > int64(common.MaxWalletQuota)-params.InitialFundQuota {
				return ErrWalletQuotaLimitExceeded
			}
		}

		contactInfo := strings.TrimSpace(params.ContactInfo)
		if contactInfo == "" {
			contactInfo = beforeApp.ContactInfo
		}

		createParams := CreateAgentParams{
			UserID:                  targetUser.Id,
			Name:                    name,
			SubdomainPrefix:         prefix,
			BrandName:               brandName,
			LogoURL:                 logoURL,
			FooterHTML:              params.FooterHTML,
			ContactInfo:             contactInfo,
			DefaultWholesaleRatio:   ratio,
			AllowedModels:           params.AllowedModels,
			AllowedGroups:           params.AllowedGroups,
			DefaultSubUserGroup:     defaultGroup,
			AllowSelfRegister:       params.AllowSelfRegister,
			AllowSubOnlineTopUp:     params.AllowSubOnlineTopUp,
			AllowSelfOnlineTopUp:    params.AllowSelfOnlineTopUp,
			AllowCreateSubAgent:     &allowCreateSubAgentVal,
			MaxSubAgents:            &maxSubAgentsVal,
			EnforceAPIHostIsolation: params.EnforceAPIHostIsolation,
			RegisterWelcomeQuota:    params.RegisterWelcomeQuota,
			MaxSubUsers:             params.MaxSubUsers,
			Remark:                  params.Remark,
			OperatorUserID:          params.ReviewerUserID,
			OperatorRole:            params.ReviewerRole,
		}
		agent, err := createAgentEntityForUserTx(tx, &targetUser, createParams, prefix, ratio, name, brandName, defaultGroup, now)
		if err != nil {
			return err
		}
		createdAgent = agent

		// Optional initial platform fund inside the same atomic transaction.
		// Use relative quota update so SQLite (where FOR UPDATE is a no-op) never clobbers concurrent deltas.
		if params.InitialFundQuota > 0 {
			beforeQuota := int64(targetUser.Quota)
			afterQuota := beforeQuota + params.InitialFundQuota
			if err := tx.Model(&User{}).Where("id = ?", targetUser.Id).Update("quota", gorm.Expr("quota + ?", params.InitialFundQuota)).Error; err != nil {
				return err
			}
			targetUser.Quota = int(afterQuota)
			fundRemark := strings.TrimSpace(params.ReviewRemark)
			if fundRemark == "" {
				fundRemark = "Initial platform fund upon agent application approval"
			}
			ledger := AgentLedger{
				IdempotencyKey:   idemKey,
				AgentID:          createdAgent.ID,
				SubUserID:        0,
				Type:             AgentLedgerTypePlatformFund,
				Amount:           params.InitialFundQuota,
				AgentQuotaBefore: beforeQuota,
				AgentQuotaAfter:  afterQuota,
				SubQuotaBefore:   0,
				SubQuotaAfter:    0,
				OperatorUserID:   params.ReviewerUserID,
				OperatorRole:     defaultOperatorRole(params.ReviewerRole),
				RefID:            createdAgent.Code,
				Remark:           fundRemark,
				CreatedAt:        now,
			}
			if err := tx.Create(&ledger).Error; err != nil {
				// Return wrapped error so DB.Transaction rolls back cleanly (prevents PG 25P02).
				return errAgentLedgerCreateFailed{cause: err}
			}
			fundLedger = &ledger
			fundDelta = params.InitialFundQuota
		}

		reviewRemark := strings.TrimSpace(params.ReviewRemark)
		afterApp = beforeApp
		afterApp.Status = AgentApplicationStatusApproved
		afterApp.ReviewerUserID = params.ReviewerUserID
		afterApp.ReviewRemark = reviewRemark
		afterApp.ApprovedAgentID = createdAgent.ID
		afterApp.ReviewedAt = now
		afterApp.UpdatedAt = now
		return tx.Model(&AgentApplication{}).
			Where("id = ? AND status = ?", beforeApp.ID, AgentApplicationStatusPending).
			Updates(map[string]any{
				"status":            AgentApplicationStatusApproved,
				"reviewer_user_id":  params.ReviewerUserID,
				"review_remark":     reviewRemark,
				"approved_agent_id": createdAgent.ID,
				"reviewed_at":       now,
				"updated_at":        now,
			}).Error
	})
	if err != nil {
		var ledgerCreateErr errAgentLedgerCreateFailed
		if errors.As(err, &ledgerCreateErr) {
			var existing AgentLedger
			if lookupErr := DB.Where("idempotency_key = ?", idemKey).First(&existing).Error; lookupErr == nil {
				return nil, ErrAgentIdempotencyConflict
			}
			return nil, ledgerCreateErr.cause
		}
		// Only map concurrent unique-index races when the agents INSERT itself failed,
		// never rewriting ErrAgentApplicationAlreadyProcessed or precondition errors.
		var agentCreateErr errAgentCreateFailed
		if errors.As(err, &agentCreateErr) {
			var prefixCount int64
			if DB.Model(&Agent{}).Where("subdomain_prefix = ?", prefix).Count(&prefixCount).Error == nil && prefixCount > 0 {
				return nil, ErrAgentSubdomainTaken
			}
			if beforeApp.UserID > 0 {
				var userAgentCount int64
				if DB.Model(&Agent{}).Where("user_id = ?", beforeApp.UserID).Count(&userAgentCount).Error == nil && userAgentCount > 0 {
					return nil, ErrAgentAlreadyExists
				}
			}
			return nil, agentCreateErr.cause
		}
		return nil, err
	}

	if fundDelta > 0 {
		SyncAgentUserQuotaCacheDelta(targetUser.Id, fundDelta)
	}
	BumpSyncTopic(SyncTopicAgents)

	return &ApproveAgentApplicationResult{
		BeforeApplication: &beforeApp,
		AfterApplication:  &afterApp,
		Agent:             createdAgent,
		User:              &targetUser,
		FundLedger:        fundLedger,
	}, nil
}

// ListMyAgentApplications returns a user's own applications (newest first).
func ListMyAgentApplications(userID int, limit int) ([]*AgentApplicationRow, error) {
	if userID <= 0 {
		return nil, nil
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	var apps []*AgentApplication
	if err := DB.Where("user_id = ?", userID).Order("id desc").Limit(limit).Find(&apps).Error; err != nil {
		return nil, err
	}
	return enrichAgentApplicationRows(apps, false), nil
}

// CountPendingAgentApplications returns the global number of pending
// agent applications via an indexed status count.
func CountPendingAgentApplications() (int64, error) {
	var count int64
	if err := DB.Model(&AgentApplication{}).
		Where("status = ?", AgentApplicationStatusPending).
		Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

// ListAdminAgentApplications lists applications for platform admins with
// status/keyword filtering plus the global pending count for the tab badge.
func ListAdminAgentApplications(filter AgentApplicationListFilter, startIdx, num int) ([]*AgentApplicationRow, int64, int64, error) {
	st := strings.TrimSpace(filter.Status)
	kw := strings.TrimSpace(filter.Keyword)

	tx := DB.Table("agent_applications")
	if kw != "" {
		// Only join users when keyword filtering matches applicant username/email;
		// user metadata for the returned page is batch-hydrated by enrichAgentApplicationRows.
		tx = tx.Joins("LEFT JOIN users ON users.id = agent_applications.user_id")
	}

	if st != "" && st != "all" {
		tx = tx.Where("agent_applications.status = ?", st)
	}
	if kw != "" {
		like := "%" + strings.ToLower(kw) + "%"
		tx = tx.Where(
			"LOWER(agent_applications.desired_name) LIKE ? OR LOWER(agent_applications.desired_brand_name) LIKE ? OR LOWER(agent_applications.desired_prefix) LIKE ? OR LOWER(agent_applications.contact_info) LIKE ? OR LOWER(users.username) LIKE ? OR LOWER(users.email) LIKE ?",
			like, like, like, like, like, like,
		)
	}

	var total int64
	if err := tx.Count(&total).Error; err != nil {
		return nil, 0, 0, err
	}

	var apps []*AgentApplication
	if err := tx.Select("agent_applications.*").Order("agent_applications.id desc").Limit(num).Offset(startIdx).Scan(&apps).Error; err != nil {
		return nil, 0, 0, err
	}

	var pendingCount int64
	if st == AgentApplicationStatusPending && kw == "" {
		pendingCount = total
	} else {
		var err error
		pendingCount, err = CountPendingAgentApplications()
		if err != nil {
			return nil, 0, 0, err
		}
	}

	return enrichAgentApplicationRows(apps, true), total, pendingCount, nil
}

func enrichAgentApplicationRows(apps []*AgentApplication, includeReviewer bool) []*AgentApplicationRow {
	rows := make([]*AgentApplicationRow, 0, len(apps))
	if len(apps) == 0 {
		return rows
	}

	userIDSet := make(map[int]struct{}, len(apps)*2)
	agentIDSet := make(map[int64]struct{}, len(apps))
	for _, a := range apps {
		if a == nil {
			continue
		}
		if a.UserID > 0 {
			userIDSet[a.UserID] = struct{}{}
		}
		if includeReviewer && a.ReviewerUserID > 0 {
			userIDSet[a.ReviewerUserID] = struct{}{}
		}
		if a.ApprovedAgentID > 0 {
			agentIDSet[a.ApprovedAgentID] = struct{}{}
		}
	}

	userMap := make(map[int]User, len(userIDSet))
	if len(userIDSet) > 0 && DB != nil {
		userIDs := make([]int, 0, len(userIDSet))
		for id := range userIDSet {
			userIDs = append(userIDs, id)
		}
		var users []User
		if err := DB.Unscoped().Select("id, username, display_name, email, quota, used_quota, status").Where("id IN ?", userIDs).Find(&users).Error; err == nil {
			for _, u := range users {
				userMap[u.Id] = u
			}
		}
	}

	agentMap := make(map[int64]Agent, len(agentIDSet))
	if len(agentIDSet) > 0 && DB != nil {
		agentIDs := make([]int64, 0, len(agentIDSet))
		for id := range agentIDSet {
			agentIDs = append(agentIDs, id)
		}
		var agents []Agent
		if err := DB.Select("id, code, subdomain_prefix").Where("id IN ?", agentIDs).Find(&agents).Error; err == nil {
			for _, ag := range agents {
				agentMap[ag.ID] = ag
			}
		}
	}

	var takenPrefixes map[string]bool
	var takenNames map[string]bool
	var takenBrands map[string]bool
	if includeReviewer && DB != nil {
		prefixSet := make(map[string]struct{})
		nameSet := make(map[string]struct{})
		brandSet := make(map[string]struct{})
		for _, a := range apps {
			if a == nil || a.Status != AgentApplicationStatusPending {
				continue
			}
			if p := normalizeAgentUniqueText(a.DesiredPrefix); p != "" {
				prefixSet[p] = struct{}{}
			}
			if n := normalizeAgentUniqueText(a.DesiredName); n != "" {
				nameSet[n] = struct{}{}
			}
			if b := effectiveAgentBrandLower(a.DesiredBrandName, a.DesiredName); b != "" {
				brandSet[b] = struct{}{}
			}
		}
		if len(prefixSet) > 0 || len(nameSet) > 0 || len(brandSet) > 0 {
			var clauses []string
			var args []any
			if len(prefixSet) > 0 {
				prefixes := make([]string, 0, len(prefixSet))
				for p := range prefixSet {
					prefixes = append(prefixes, p)
				}
				clauses = append(clauses, "subdomain_prefix IN ?")
				args = append(args, prefixes)
			}
			if len(nameSet) > 0 {
				names := make([]string, 0, len(nameSet))
				for n := range nameSet {
					names = append(names, n)
				}
				clauses = append(clauses, "LOWER(name) IN ?")
				args = append(args, names)
			}
			if len(brandSet) > 0 {
				brands := make([]string, 0, len(brandSet))
				for b := range brandSet {
					brands = append(brands, b)
				}
				clauses = append(clauses, "LOWER(CASE WHEN brand_name <> '' THEN brand_name ELSE name END) IN ?")
				args = append(args, brands)
			}
			var existing []struct {
				SubdomainPrefix string
				Name            string
				BrandName       string
			}
			if err := DB.Model(&Agent{}).
				Select("subdomain_prefix, name, brand_name").
				Where(strings.Join(clauses, " OR "), args...).
				Scan(&existing).Error; err == nil {
				takenPrefixes = make(map[string]bool, len(existing))
				takenNames = make(map[string]bool, len(existing))
				takenBrands = make(map[string]bool, len(existing))
				for _, ag := range existing {
					if p := normalizeAgentUniqueText(ag.SubdomainPrefix); p != "" {
						takenPrefixes[p] = true
					}
					if n := normalizeAgentUniqueText(ag.Name); n != "" {
						takenNames[n] = true
					}
					if b := effectiveAgentBrandLower(ag.BrandName, ag.Name); b != "" {
						takenBrands[b] = true
					}
				}
			}
		}
	}

	rootDomain := agent_setting.RootDomain()
	cooldownHours := agent_setting.ApplyCooldownHours()
	for _, a := range apps {
		if a == nil {
			continue
		}
		row := &AgentApplicationRow{AgentApplication: *a}
		if includeReviewer && a.Status == AgentApplicationStatusPending {
			row.Conflicts = &AgentApplicationConflicts{
				Prefix:    takenPrefixes[normalizeAgentUniqueText(a.DesiredPrefix)],
				Name:      takenNames[normalizeAgentUniqueText(a.DesiredName)],
				BrandName: takenBrands[effectiveAgentBrandLower(a.DesiredBrandName, a.DesiredName)],
			}
		}
		if a.Status == AgentApplicationStatusRejected && a.ReviewedAt > 0 && cooldownHours > 0 {
			row.CooldownUntil = a.ReviewedAt + int64(cooldownHours)*3600
		}
		if u, ok := userMap[a.UserID]; ok {
			row.Username = u.Username
			row.DisplayName = u.DisplayName
			row.Email = u.Email
			row.UserQuota = int64(u.Quota)
			row.UserUsedQuota = int64(u.UsedQuota)
			row.UserStatus = u.Status
		}
		if includeReviewer {
			if reviewer, ok := userMap[a.ReviewerUserID]; ok {
				row.ReviewerUsername = reviewer.Username
			}
		} else {
			row.ReviewerUserID = 0
			row.ReviewerUsername = ""
		}
		if ag, ok := agentMap[a.ApprovedAgentID]; ok {
			row.ApprovedAgentCode = ag.Code
			row.ApprovedSubdomainURL = "https://" + ag.SubdomainPrefix + "." + rootDomain
		}
		rows = append(rows, row)
	}
	return rows
}
