package model

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const (
	AgentStatusActive    = 1
	AgentStatusSuspended = 2
	AgentStatusDisabled  = 3

	SyncTopicAgents       = "agents"
	SyncTopicAgentPricing = "agent_pricing"
)

var (
	ErrAgentNotFound                        = errors.New("agent not found")
	ErrAgentAlreadyExists                   = errors.New("agent already exists for this user")
	ErrAgentSubdomainTaken                  = errors.New("subdomain prefix is already in use")
	ErrAgentInvalidUser                     = errors.New("target user cannot become an agent")
	ErrAgentUserNegativeQuota               = errors.New("target user has negative wallet balance")
	ErrAgentUserHasActiveSubscription       = errors.New("target user has an active platform subscription")
	ErrAgentUserHasPendingTopUp             = errors.New("target user has a pending platform top-up order")
	ErrAgentUserHasPendingSubscriptionOrder = errors.New("target user has a pending platform subscription order")
	ErrAgentUserHasPendingTask              = errors.New("target user has in-progress async tasks")
	ErrAgentSubUserWhitelistExceedsAgent    = errors.New("sub-user allowed models or groups must be a subset of agent whitelist")
	ErrAgentInactive                        = errors.New("agent is not active")
	ErrAgentIdempotencyConflict             = errors.New("idempotency key conflict")
	ErrAgentInsufficientBalance             = errors.New("insufficient wallet balance")
	ErrAgentRecallExceedsTransferred        = errors.New("recall amount exceeds net quota transferred by agent")
	ErrAgentSubUserLimitExceeded            = errors.New("agent sub-user limit exceeded")
	ErrAgentSubUserNotFound                 = errors.New("agent sub-user not found")
	ErrAgentPricingTemplateNotFound         = errors.New("agent pricing template not found")
	ErrAgentPricingTemplateInUse            = errors.New("agent pricing template is in use or default")
	ErrAgentPricingVersionConflict          = errors.New("agent pricing template version conflict")
)

// AgentValidationError represents a client input validation failure from model
// methods so controllers consistently map it to HTTP 400 Bad Request.
type AgentValidationError struct {
	Message string
}

func (e *AgentValidationError) Error() string {
	return e.Message
}

func newAgentValidationError(msg string) error {
	return &AgentValidationError{Message: msg}
}

// errAgentCreateFailed wraps an agents INSERT failure so the transaction rolls
// back cleanly before checking for unique-index races outside the TX.
type errAgentCreateFailed struct {
	cause error
}

func (e errAgentCreateFailed) Error() string {
	return e.cause.Error()
}

func (e errAgentCreateFailed) Unwrap() error {
	return e.cause
}

// StringListJSON stores a string slice as a JSON array in a TEXT column across
// SQLite, MySQL, and PostgreSQL. Value always returns a string (never []byte)
// to stay compatible with PostgreSQL simple protocol.
type StringListJSON []string

func (s *StringListJSON) Scan(val any) error {
	raw := jsonScanBytes(val)
	if len(raw) == 0 {
		*s = nil
		return nil
	}
	var out []string
	if err := common.Unmarshal(raw, &out); err != nil {
		return err
	}
	*s = out
	return nil
}

func (s StringListJSON) Value() (driver.Value, error) {
	if len(s) == 0 {
		return "[]", nil
	}
	b, err := common.Marshal([]string(s))
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// JSONText stores arbitrary JSON text in a TEXT column across all three DBs.
// Value always returns a string (never []byte).
type JSONText string

func (j *JSONText) Scan(val any) error {
	raw := jsonScanBytes(val)
	if len(raw) == 0 {
		*j = ""
		return nil
	}
	*j = JSONText(string(raw))
	return nil
}

func (j JSONText) Value() (driver.Value, error) {
	return string(j), nil
}

// DecimalString stores fixed-scale decimal values in decimal(18,6) columns and
// scans cleanly across SQLite (float64/int64), MySQL ([]byte), and PostgreSQL (string).
type DecimalString string

func (d *DecimalString) Scan(val any) error {
	if val == nil {
		*d = "0.000000"
		return nil
	}
	switch v := val.(type) {
	case string:
		*d = normalizeDecimalString(v)
	case []byte:
		*d = normalizeDecimalString(string(v))
	case float64:
		*d = DecimalString(decimal.NewFromFloat(v).StringFixed(6))
	case float32:
		*d = DecimalString(decimal.NewFromFloat32(v).StringFixed(6))
	case int64:
		*d = DecimalString(decimal.NewFromInt(v).StringFixed(6))
	case int:
		*d = DecimalString(decimal.NewFromInt(int64(v)).StringFixed(6))
	default:
		*d = normalizeDecimalString(fmt.Sprint(v))
	}
	return nil
}

func (d DecimalString) Value() (driver.Value, error) {
	s := strings.TrimSpace(string(d))
	if s == "" {
		return "0.000000", nil
	}
	dec, err := decimal.NewFromString(s)
	if err != nil {
		return nil, fmt.Errorf("invalid decimal value %q: %w", s, err)
	}
	return dec.StringFixed(6), nil
}

func (d DecimalString) Decimal() (decimal.Decimal, error) {
	s := strings.TrimSpace(string(d))
	if s == "" {
		return decimal.Zero, nil
	}
	return decimal.NewFromString(s)
}

func normalizeDecimalString(raw string) DecimalString {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "0.000000"
	}
	dec, err := decimal.NewFromString(raw)
	if err != nil {
		return DecimalString(raw)
	}
	return DecimalString(dec.StringFixed(6))
}

func FormatDecimalString(d decimal.Decimal) DecimalString {
	return DecimalString(d.StringFixed(6))
}

type Agent struct {
	ID                      int64            `json:"id" gorm:"primaryKey"`
	UserID                  int              `json:"user_id" gorm:"not null;uniqueIndex:uk_agents_user_id"`
	Code                    string           `json:"code" gorm:"type:varchar(32);not null;uniqueIndex:uk_agents_code"`
	Name                    string           `json:"name" gorm:"type:varchar(64);not null"`
	Status                  int              `json:"status" gorm:"not null;default:1;index:idx_agents_status"`
	SubdomainPrefix         string           `json:"subdomain_prefix" gorm:"type:varchar(32);not null;uniqueIndex:uk_agents_subdomain_prefix"`
	BrandName               string           `json:"brand_name" gorm:"type:varchar(64);not null;default:''"`
	LogoURL                 string           `json:"logo_url" gorm:"type:varchar(512);not null;default:''"`
	FooterHTML              string           `json:"footer_html" gorm:"type:text"`
	ContactInfo             string           `json:"contact_info" gorm:"type:varchar(255);not null;default:''"`
	PortalConfig            PortalConfigJSON `json:"portal_config" gorm:"type:text"`
	DefaultWholesaleRatio   DecimalString    `json:"default_wholesale_ratio" gorm:"type:decimal(18,6);not null;default:1.000000"`
	AllowedModels           StringListJSON   `json:"allowed_models" gorm:"type:text"`
	AllowedGroups           StringListJSON   `json:"allowed_groups" gorm:"type:text"`
	DefaultSubUserGroup     string           `json:"default_sub_user_group" gorm:"type:varchar(64);not null;default:'default'"`
	DefaultTemplateID       int64            `json:"default_template_id" gorm:"not null;default:0"`
	AllowSelfRegister       int              `json:"allow_self_register" gorm:"not null;default:1"`
	DisableSubOnlineTopUp   int              `json:"-" gorm:"column:disable_sub_online_topup;type:int;not null;default:0"`
	EnforceAPIHostIsolation int              `json:"enforce_api_host_isolation" gorm:"not null;default:0"`
	RegisterWelcomeQuota    int64            `json:"register_welcome_quota" gorm:"type:bigint;not null;default:0"`
	MaxSubUsers             int              `json:"max_sub_users" gorm:"not null;default:500"`
	InitialWalletQuota      int64            `json:"initial_wallet_quota" gorm:"type:bigint;not null;default:0"`
	InitialUsedQuota        int64            `json:"initial_used_quota" gorm:"type:bigint;not null;default:0"`
	Remark                  string           `json:"remark" gorm:"type:varchar(255);not null;default:''"`
	CreatedAt               int64            `json:"created_at" gorm:"type:bigint;not null;index"`
	UpdatedAt               int64            `json:"updated_at" gorm:"type:bigint;not null"`
}

func (Agent) TableName() string {
	return "agents"
}

func (a *Agent) AllowsSubOnlineTopUp() bool {
	return a != nil && a.DisableSubOnlineTopUp == 0
}

func migrateAgentTables() error {
	return DB.AutoMigrate(
		&Agent{},
		&AgentSubUser{},
		&AgentPricingTemplate{},
		&AgentPriceRule{},
		&AgentLedger{},
		&AgentProfitRecord{},
		&AgentAuditLog{},
		&AgentApplication{},
	)
}

// InitAgentDialectCols synchronizes dialect-specific column identifiers
// (commonGroupCol, commonKeyCol) when tests bind model.DB directly without InitDB.
func InitAgentDialectCols() {
	initCol()
}

func NormalizeStringList(items []string) StringListJSON {
	if len(items) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, raw := range items {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		if _, ok := seen[v]; !ok {
			seen[v] = struct{}{}
			out = append(out, v)
		}
	}
	slices.Sort(out)
	return StringListJSON(out)
}

func isSubsetOfStrings(parent, child []string) bool {
	if len(parent) == 0 || len(child) == 0 {
		return true
	}
	allowed := make(map[string]struct{}, len(parent))
	for _, item := range parent {
		allowed[item] = struct{}{}
	}
	for _, item := range child {
		if _, ok := allowed[item]; !ok {
			return false
		}
	}
	return true
}

func GetAgentByID(id int64) (*Agent, error) {
	if id <= 0 {
		return nil, ErrAgentNotFound
	}
	var agent Agent
	if err := DB.Where("id = ?", id).First(&agent).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAgentNotFound
		}
		return nil, err
	}
	return &agent, nil
}

func GetAgentByUserID(userID int) (*Agent, error) {
	if userID <= 0 {
		return nil, ErrAgentNotFound
	}
	var agent Agent
	if err := DB.Where("user_id = ?", userID).First(&agent).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAgentNotFound
		}
		return nil, err
	}
	return &agent, nil
}

func GetAgentByPrefix(prefix string) (*Agent, error) {
	prefix = strings.ToLower(strings.TrimSpace(prefix))
	if prefix == "" {
		return nil, ErrAgentNotFound
	}
	var agent Agent
	if err := DB.Where("subdomain_prefix = ?", prefix).First(&agent).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAgentNotFound
		}
		return nil, err
	}
	return &agent, nil
}

type AgentListFilter struct {
	Status  int
	Keyword string
}

func ListAgents(filter AgentListFilter, startIdx, num int) ([]*Agent, int64, error) {
	tx := DB.Model(&Agent{})
	if filter.Status > 0 {
		tx = tx.Where("status = ?", filter.Status)
	}
	if kw := strings.TrimSpace(filter.Keyword); kw != "" {
		like := "%" + kw + "%"
		tx = tx.Where("name LIKE ? OR code LIKE ? OR subdomain_prefix LIKE ? OR brand_name LIKE ?", like, like, like, like)
	}
	var total int64
	if err := tx.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var agents []*Agent
	if err := tx.Order("id desc").Limit(num).Offset(startIdx).Find(&agents).Error; err != nil {
		return nil, 0, err
	}
	return agents, total, nil
}

// AgentBatchStat aggregates per-agent dashboard stats in bulk (eliminating N+1).
type AgentBatchStat struct {
	Username           string
	WalletQuota        int64
	SubUserCount       int64
	PendingProfitQuota int64
	SettledProfitQuota int64
}

func BatchGetAgentStats(agents []*Agent) map[int64]AgentBatchStat {
	stats := make(map[int64]AgentBatchStat, len(agents))
	if len(agents) == 0 || DB == nil {
		return stats
	}
	agentIDs := make([]int64, 0, len(agents))
	userIDs := make([]int, 0, len(agents))
	agentByUserID := make(map[int]int64, len(agents))
	for _, a := range agents {
		if a == nil {
			continue
		}
		agentIDs = append(agentIDs, a.ID)
		userIDs = append(userIDs, a.UserID)
		agentByUserID[a.UserID] = a.ID
		stats[a.ID] = AgentBatchStat{}
	}

	var users []User
	if err := DB.Unscoped().Select("id, username, quota").Where("id IN ?", userIDs).Find(&users).Error; err == nil {
		for _, u := range users {
			if aid, ok := agentByUserID[u.Id]; ok {
				s := stats[aid]
				s.Username = u.Username
				s.WalletQuota = int64(u.Quota)
				stats[aid] = s
			}
		}
	}

	var subRows []struct {
		AgentID int64
		Cnt     int64
	}
	if err := DB.Model(&AgentSubUser{}).
		Select("agent_id, COUNT(*) AS cnt").
		Where("agent_id IN ?", agentIDs).
		Group("agent_id").
		Scan(&subRows).Error; err == nil {
		for _, r := range subRows {
			s := stats[r.AgentID]
			s.SubUserCount = r.Cnt
			stats[r.AgentID] = s
		}
	}

	var profitRows []struct {
		AgentID   int64
		Status    string
		ProfitSum int64
	}
	if err := DB.Model(&AgentProfitRecord{}).
		Select("agent_id, status, COALESCE(SUM(profit_quota), 0) AS profit_sum").
		Where("agent_id IN ? AND status IN ?", agentIDs, []string{AgentProfitStatusPending, AgentProfitStatusSettled}).
		Group("agent_id, status").
		Scan(&profitRows).Error; err == nil {
		for _, r := range profitRows {
			s := stats[r.AgentID]
			switch r.Status {
			case AgentProfitStatusPending:
				s.PendingProfitQuota = r.ProfitSum
			case AgentProfitStatusSettled:
				s.SettledProfitQuota = r.ProfitSum
			}
			stats[r.AgentID] = s
		}
	}
	return stats
}

type CreateAgentParams struct {
	// Bind existing user if UserID > 0; otherwise create a new common user with Username & Password.
	UserID                        int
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
	EnforceAPIHostIsolation       int
	RegisterWelcomeQuota          int64
	MaxSubUsers                   int
	Remark                        string
	OperatorUserID                int
	OperatorRole                  string
}

// checkExistingUserAgentEligibilityTx verifies that targetUser satisfies all
// platform identity and accounting preconditions to become an agent.
func checkExistingUserAgentEligibilityTx(tx *gorm.DB, targetUser *User, now int64) error {
	if targetUser == nil || targetUser.Role != common.RoleCommonUser || targetUser.Status != common.UserStatusEnabled {
		return ErrAgentInvalidUser
	}
	// P1-8: reject existing users with negative wallet balance to preserve day-0 reconciliation.
	if targetUser.Quota < 0 {
		return ErrAgentUserNegativeQuota
	}
	var existingAgentCount int64
	if err := tx.Model(&Agent{}).Where("user_id = ?", targetUser.Id).Count(&existingAgentCount).Error; err != nil {
		return err
	}
	if existingAgentCount > 0 {
		return ErrAgentAlreadyExists
	}
	var subCount int64
	if err := tx.Model(&AgentSubUser{}).Where("user_id = ?", targetUser.Id).Count(&subCount).Error; err != nil {
		return err
	}
	if subCount > 0 {
		return ErrAgentInvalidUser
	}
	// P0-5: reject binding users with active subscriptions or pending top-up/subscription orders.
	if tx.Migrator().HasTable(&UserSubscription{}) {
		var activeSubCount int64
		if err := tx.Model(&UserSubscription{}).
			Where("user_id = ? AND status = ? AND end_time > ?", targetUser.Id, "active", now).
			Count(&activeSubCount).Error; err != nil {
			return err
		}
		if activeSubCount > 0 {
			return ErrAgentUserHasActiveSubscription
		}
	}
	if tx.Migrator().HasTable(&TopUp{}) {
		var pendingTopUpCount int64
		if err := tx.Model(&TopUp{}).
			Where("user_id = ? AND status = ?", targetUser.Id, common.TopUpStatusPending).
			Count(&pendingTopUpCount).Error; err != nil {
			return err
		}
		if pendingTopUpCount > 0 {
			return ErrAgentUserHasPendingTopUp
		}
	}
	if tx.Migrator().HasTable(&SubscriptionOrder{}) {
		var pendingSubOrderCount int64
		if err := tx.Model(&SubscriptionOrder{}).
			Where("user_id = ? AND status = ?", targetUser.Id, common.TopUpStatusPending).
			Count(&pendingSubOrderCount).Error; err != nil {
			return err
		}
		if pendingSubOrderCount > 0 {
			return ErrAgentUserHasPendingSubscriptionOrder
		}
	}
	if tx.Migrator().HasTable(&Task{}) {
		var pendingTaskCount int64
		if err := tx.Model(&Task{}).
			Where("user_id = ? AND status IN ?", targetUser.Id, []TaskStatus{
				TaskStatusNotStart,
				TaskStatusSubmitted,
				TaskStatusQueued,
				TaskStatusInProgress,
			}).
			Count(&pendingTaskCount).Error; err != nil {
			return err
		}
		if pendingTaskCount > 0 {
			return ErrAgentUserHasPendingTask
		}
	}
	if tx.Migrator().HasTable(&Midjourney{}) {
		var pendingMjCount int64
		if err := tx.Model(&Midjourney{}).
			Where("user_id = ? AND status IN ?", targetUser.Id, []string{
				"NOT_START",
				"SUBMITTED",
				"QUEUED",
				"IN_PROGRESS",
				"MODAL",
			}).
			Count(&pendingMjCount).Error; err != nil {
			return err
		}
		if pendingMjCount > 0 {
			return ErrAgentUserHasPendingTask
		}
	}
	return nil
}

// createAgentEntityForUserTx creates an Agent row, its default pricing template,
// and its day-0 initial balance ledger inside an active transaction where
// targetUser has already been locked and validated.
func createAgentEntityForUserTx(tx *gorm.DB, targetUser *User, params CreateAgentParams, prefix string, ratio decimal.Decimal, name string, brandName string, defaultGroup string, now int64) (*Agent, error) {
	initialWallet := int64(targetUser.Quota)
	initialUsed := int64(targetUser.UsedQuota)
	disableSubOnlineTopUp := 0
	if params.AllowSubOnlineTopUp != nil && !*params.AllowSubOnlineTopUp {
		disableSubOnlineTopUp = 1
	}

	createdAgent := Agent{
		UserID:                  targetUser.Id,
		Code:                    "AG-" + strings.ToUpper(common.GetRandomString(8)),
		Name:                    name,
		Status:                  AgentStatusActive,
		SubdomainPrefix:         prefix,
		BrandName:               brandName,
		LogoURL:                 strings.TrimSpace(params.LogoURL),
		FooterHTML:              params.FooterHTML,
		ContactInfo:             strings.TrimSpace(params.ContactInfo),
		PortalConfig:            PortalConfigJSON(DefaultAgentPortalConfig()),
		DefaultWholesaleRatio:   FormatDecimalString(ratio),
		AllowedModels:           NormalizeStringList(params.AllowedModels),
		AllowedGroups:           NormalizeStringList(params.AllowedGroups),
		DefaultSubUserGroup:     defaultGroup,
		AllowSelfRegister:       boolInt(params.AllowSelfRegister != 0),
		DisableSubOnlineTopUp:   disableSubOnlineTopUp,
		EnforceAPIHostIsolation: boolInt(params.EnforceAPIHostIsolation != 0),
		RegisterWelcomeQuota:    params.RegisterWelcomeQuota,
		MaxSubUsers:             params.MaxSubUsers,
		InitialWalletQuota:      initialWallet,
		InitialUsedQuota:        initialUsed,
		Remark:                  strings.TrimSpace(params.Remark),
		CreatedAt:               now,
		UpdatedAt:               now,
	}
	if err := tx.Create(&createdAgent).Error; err != nil {
		return nil, errAgentCreateFailed{cause: err}
	}

	canonicalCode := "AG-" + strconv.FormatInt(10000+createdAgent.ID, 10)
	if err := tx.Model(&Agent{}).Where("id = ?", createdAgent.ID).Update("code", canonicalCode).Error; err == nil {
		createdAgent.Code = canonicalCode
	}

	defaultTpl := AgentPricingTemplate{
		AgentID:            createdAgent.ID,
		Name:               "Default",
		Description:        "Default retail pricing template",
		DefaultMarkupRatio: FormatDecimalString(decimal.NewFromInt(1)),
		IsDefault:          1,
		Version:            1,
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	if err := tx.Create(&defaultTpl).Error; err != nil {
		return nil, err
	}
	createdAgent.DefaultTemplateID = defaultTpl.ID
	if err := tx.Model(&Agent{}).Where("id = ?", createdAgent.ID).Update("default_template_id", defaultTpl.ID).Error; err != nil {
		return nil, err
	}

	if initialWallet > 0 {
		ledger := AgentLedger{
			IdempotencyKey:   fmt.Sprintf("agent_init:%d", createdAgent.ID),
			AgentID:          createdAgent.ID,
			SubUserID:        0,
			Type:             AgentLedgerTypeInitBalance,
			Amount:           initialWallet,
			AgentQuotaBefore: 0,
			AgentQuotaAfter:  initialWallet,
			OperatorUserID:   params.OperatorUserID,
			OperatorRole:     defaultOperatorRole(params.OperatorRole),
			RefID:            createdAgent.Code,
			Remark:           "Initial wallet balance carried into agent account",
			CreatedAt:        now,
		}
		if err := tx.Create(&ledger).Error; err != nil {
			return nil, err
		}
	}
	return &createdAgent, nil
}

func CreateAgentTx(params CreateAgentParams) (*Agent, *User, error) {
	prefix, err := agent_setting.ValidateSubdomainPrefix(params.SubdomainPrefix)
	if err != nil {
		return nil, nil, err
	}
	name := strings.TrimSpace(params.Name)
	if name == "" {
		return nil, nil, newAgentValidationError("Agent name is required")
	}
	ratio := params.DefaultWholesaleRatio
	if !params.DefaultWholesaleRatioExplicit && ratio.IsZero() {
		ratio = decimal.NewFromInt(1)
	}
	if ratio.LessThan(minAgentWholesaleRatio) || ratio.GreaterThan(decimal.NewFromInt(100)) {
		return nil, nil, newAgentValidationError("Wholesale ratio must be between 0.000001 and 100")
	}
	if params.MaxSubUsers <= 0 {
		params.MaxSubUsers = 500
	}
	if params.RegisterWelcomeQuota < 0 || params.RegisterWelcomeQuota > common.MaxWalletQuota {
		return nil, nil, newAgentValidationError("Invalid register welcome quota")
	}
	defaultGroup := strings.TrimSpace(params.DefaultSubUserGroup)
	if defaultGroup == "" {
		defaultGroup = "default"
	}
	normalizedGroups := NormalizeStringList(params.AllowedGroups)
	if len(normalizedGroups) > 0 && !slices.Contains(normalizedGroups, defaultGroup) {
		return nil, nil, newAgentValidationError("Default sub-user group must be included in allowed groups")
	}
	brandName := strings.TrimSpace(params.BrandName)
	if brandName == "" {
		brandName = name
	}

	now := common.GetTimestamp()
	var createdAgent *Agent
	var targetUser User
	createdNewUser := false

	err = DB.Transaction(func(tx *gorm.DB) error {
		var prefixCount int64
		if err := tx.Model(&Agent{}).Where("subdomain_prefix = ?", prefix).Count(&prefixCount).Error; err != nil {
			return err
		}
		if prefixCount > 0 {
			return ErrAgentSubdomainTaken
		}

		if params.UserID > 0 {
			if err := lockForUpdate(tx).Where("id = ?", params.UserID).First(&targetUser).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrAgentInvalidUser
				}
				return err
			}
			if err := checkExistingUserAgentEligibilityTx(tx, &targetUser, now); err != nil {
				return err
			}
		} else {
			username := strings.TrimSpace(params.Username)
			if username == "" || len(params.Password) < 8 {
				return newAgentValidationError("Username and password (at least 8 characters) are required")
			}
			email := NormalizeEmail(params.Email)
			if err := withNormalizedEmailLock(tx, email, func(tx *gorm.DB) error {
				var existCount int64
				if err := tx.Unscoped().Model(&User{}).Where("username = ?", username).Count(&existCount).Error; err != nil {
					return err
				}
				if existCount > 0 {
					return newAgentValidationError("Username already exists or has been deleted")
				}
				targetUser = User{
					Username:    username,
					Password:    params.Password,
					Email:       email,
					DisplayName: name,
					Role:        common.RoleCommonUser,
					Status:      common.UserStatusEnabled,
					Group:       defaultGroup,
					Quota:       0,
					AffCode:     common.GetRandomString(4),
				}
				if err := targetUser.prepareForInsert(tx); err != nil {
					return err
				}
				targetUser.SetSetting(dto.UserSetting{})
				if err := tx.Create(&targetUser).Error; err != nil {
					return err
				}
				createdNewUser = true
				return nil
			}); err != nil {
				return err
			}
		}

		agent, err := createAgentEntityForUserTx(tx, &targetUser, params, prefix, ratio, name, brandName, defaultGroup, now)
		if err != nil {
			return err
		}
		createdAgent = agent
		return nil
	})
	if err != nil {
		var createErr errAgentCreateFailed
		if errors.As(err, &createErr) {
			var prefixCount int64
			if DB.Model(&Agent{}).Where("subdomain_prefix = ?", prefix).Count(&prefixCount).Error == nil && prefixCount > 0 {
				return nil, nil, ErrAgentSubdomainTaken
			}
			if targetUser.Id > 0 {
				var userAgentCount int64
				if DB.Model(&Agent{}).Where("user_id = ?", targetUser.Id).Count(&userAgentCount).Error == nil && userAgentCount > 0 {
					return nil, nil, ErrAgentAlreadyExists
				}
			}
			return nil, nil, createErr.cause
		}
		return nil, nil, err
	}

	if createdNewUser {
		initAgentUserSidebarConfig(&targetUser)
		_ = updateUserCache(targetUser)
	}
	BumpSyncTopic(SyncTopicAgents)
	return createdAgent, &targetUser, nil
}

type UpdateAgentParams struct {
	Name                    *string
	Status                  *int
	SubdomainPrefix         *string
	BrandName               *string
	LogoURL                 *string
	FooterHTML              *string
	ContactInfo             *string
	PortalConfig            *AgentPortalConfig
	DefaultWholesaleRatio   *decimal.Decimal
	AllowedModels           *[]string
	AllowedGroups           *[]string
	DefaultSubUserGroup     *string
	DefaultTemplateID       *int64
	AllowSelfRegister       *int
	AllowSubOnlineTopUp     *bool
	EnforceAPIHostIsolation *int
	RegisterWelcomeQuota    *int64
	MaxSubUsers             *int
	Remark                  *string
}

func UpdateAgentTx(agentID int64, params UpdateAgentParams) (*Agent, *Agent, error) {
	var before Agent
	var after Agent
	now := common.GetTimestamp()
	revokeUserIDs := []int{}

	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).Where("id = ?", agentID).First(&before).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAgentNotFound
			}
			return err
		}
		after = before
		updates := map[string]any{
			"updated_at": now,
		}
		if params.Name != nil {
			n := strings.TrimSpace(*params.Name)
			if n == "" {
				return newAgentValidationError("Agent name is required")
			}
			after.Name = n
			updates["name"] = n
		}
		if params.Status != nil {
			st := *params.Status
			if st != AgentStatusActive && st != AgentStatusSuspended && st != AgentStatusDisabled {
				return newAgentValidationError("Invalid agent status")
			}
			after.Status = st
			updates["status"] = st
			if st == AgentStatusDisabled && before.Status != AgentStatusDisabled {
				revokeUserIDs = append(revokeUserIDs, before.UserID)
				var subIDs []int
				if err := tx.Model(&AgentSubUser{}).Where("agent_id = ?", agentID).Pluck("user_id", &subIDs).Error; err == nil {
					revokeUserIDs = append(revokeUserIDs, subIDs...)
				}
			}
		}
		if params.SubdomainPrefix != nil {
			prefix, err := agent_setting.ValidateSubdomainPrefix(*params.SubdomainPrefix)
			if err != nil {
				return err
			}
			if prefix != before.SubdomainPrefix {
				var count int64
				if err := tx.Model(&Agent{}).Where("subdomain_prefix = ? AND id <> ?", prefix, agentID).Count(&count).Error; err != nil {
					return err
				}
				if count > 0 {
					return ErrAgentSubdomainTaken
				}
				after.SubdomainPrefix = prefix
				updates["subdomain_prefix"] = prefix
			}
		}
		if params.BrandName != nil {
			after.BrandName = strings.TrimSpace(*params.BrandName)
			updates["brand_name"] = after.BrandName
		}
		if params.LogoURL != nil {
			after.LogoURL = strings.TrimSpace(*params.LogoURL)
			updates["logo_url"] = after.LogoURL
		}
		if params.FooterHTML != nil {
			after.FooterHTML = *params.FooterHTML
			updates["footer_html"] = after.FooterHTML
		}
		if params.ContactInfo != nil {
			after.ContactInfo = strings.TrimSpace(*params.ContactInfo)
			updates["contact_info"] = after.ContactInfo
		}
		if params.PortalConfig != nil {
			normalized := params.PortalConfig.WithDefaults()
			after.PortalConfig = PortalConfigJSON(normalized)
			updates["portal_config"] = after.PortalConfig
		}
		if params.DefaultWholesaleRatio != nil {
			r := *params.DefaultWholesaleRatio
			if r.LessThan(minAgentWholesaleRatio) || r.GreaterThan(decimal.NewFromInt(100)) {
				return newAgentValidationError("Wholesale ratio must be between 0.000001 and 100")
			}
			after.DefaultWholesaleRatio = FormatDecimalString(r)
			updates["default_wholesale_ratio"] = after.DefaultWholesaleRatio
		}
		if params.AllowedModels != nil {
			after.AllowedModels = NormalizeStringList(*params.AllowedModels)
			updates["allowed_models"] = after.AllowedModels
		}
		if params.AllowedGroups != nil {
			after.AllowedGroups = NormalizeStringList(*params.AllowedGroups)
			updates["allowed_groups"] = after.AllowedGroups
		}
		if params.DefaultSubUserGroup != nil {
			g := strings.TrimSpace(*params.DefaultSubUserGroup)
			if g == "" {
				g = "default"
			}
			after.DefaultSubUserGroup = g
			updates["default_sub_user_group"] = g
		}
		if params.AllowedGroups != nil || params.DefaultSubUserGroup != nil {
			if len(after.AllowedGroups) > 0 && !slices.Contains(after.AllowedGroups, after.DefaultSubUserGroup) {
				return newAgentValidationError("Default sub-user group must be included in allowed groups")
			}
		}
		if params.DefaultTemplateID != nil {
			tplID := *params.DefaultTemplateID
			if tplID > 0 {
				var count int64
				if err := tx.Model(&AgentPricingTemplate{}).Where("id = ? AND agent_id = ?", tplID, agentID).Count(&count).Error; err != nil {
					return err
				}
				if count == 0 {
					return ErrAgentPricingTemplateNotFound
				}
			}
			after.DefaultTemplateID = tplID
			updates["default_template_id"] = tplID
		}
		if params.AllowSelfRegister != nil {
			v := boolInt(*params.AllowSelfRegister != 0)
			after.AllowSelfRegister = v
			updates["allow_self_register"] = v
		}
		if params.AllowSubOnlineTopUp != nil {
			disabled := boolInt(!*params.AllowSubOnlineTopUp)
			after.DisableSubOnlineTopUp = disabled
			updates["disable_sub_online_topup"] = disabled
		}
		if params.EnforceAPIHostIsolation != nil {
			v := boolInt(*params.EnforceAPIHostIsolation != 0)
			after.EnforceAPIHostIsolation = v
			updates["enforce_api_host_isolation"] = v
		}
		if params.RegisterWelcomeQuota != nil {
			q := *params.RegisterWelcomeQuota
			if q < 0 || q > common.MaxWalletQuota {
				return newAgentValidationError("Invalid register welcome quota")
			}
			after.RegisterWelcomeQuota = q
			updates["register_welcome_quota"] = q
		}
		if params.MaxSubUsers != nil {
			if *params.MaxSubUsers <= 0 {
				return newAgentValidationError("Max sub-users must be positive")
			}
			after.MaxSubUsers = *params.MaxSubUsers
			updates["max_sub_users"] = *params.MaxSubUsers
		}
		if params.Remark != nil {
			after.Remark = strings.TrimSpace(*params.Remark)
			updates["remark"] = after.Remark
		}
		after.UpdatedAt = now
		return tx.Model(&Agent{}).Where("id = ?", agentID).Updates(updates).Error
	})
	if err != nil {
		return nil, nil, err
	}
	// P2-5: immediately revoke sessions of disabled agent and all sub-users (OWASP ASVS §3.3).
	for _, uid := range revokeUserIDs {
		_, _ = RevokeAllUserSessions(uid, "agent_disabled")
		_ = InvalidateUserTokensCache(uid)
	}
	BumpSyncTopic(SyncTopicAgents)
	if params.DefaultWholesaleRatio != nil {
		BumpSyncTopic(SyncTopicAgentPricing)
	}
	return &before, &after, nil
}

// SyncAgentUserQuotaCacheDelta synchronizes a committed DB wallet delta to Redis cache.
func SyncAgentUserQuotaCacheDelta(userID int, delta int64) {
	if userID <= 0 || delta == 0 || !common.RedisEnabled {
		return
	}
	if delta > 0 {
		if err := cacheIncrUserQuota(userID, delta); err != nil {
			common.SysLog(common.LogText("failed to increase cached user quota for user %d: %s", userID, err.Error()))
		}
		return
	}
	if err := cacheDecrUserQuota(userID, -delta); err != nil {
		common.SysLog(common.LogText("failed to decrease cached user quota for user %d: %s", userID, err.Error()))
	}
}

func initAgentUserSidebarConfig(user *User) {
	if user == nil || user.Id <= 0 {
		return
	}
	defaultSidebar := generateDefaultSidebarConfigForRole(user.Role)
	if defaultSidebar == "" {
		return
	}
	currentSetting := user.GetSetting()
	currentSetting.SidebarModules = defaultSidebar
	user.SetSetting(currentSetting)
	_ = DB.Model(&User{}).Where("id = ?", user.Id).Update("setting", user.Setting).Error
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func defaultOperatorRole(role string) string {
	role = strings.TrimSpace(role)
	if role == "" {
		return "system"
	}
	return role
}
