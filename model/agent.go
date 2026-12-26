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
	ErrAgentNotFound                = errors.New("agent not found")
	ErrAgentAlreadyExists           = errors.New("agent already exists for this user")
	ErrAgentSubdomainTaken          = errors.New("subdomain prefix is already in use")
	ErrAgentInvalidUser             = errors.New("target user cannot become an agent")
	ErrAgentInactive                = errors.New("agent is not active")
	ErrAgentIdempotencyConflict     = errors.New("idempotency key conflict")
	ErrAgentInsufficientBalance     = errors.New("insufficient wallet balance")
	ErrAgentSubUserLimitExceeded    = errors.New("agent sub-user limit exceeded")
	ErrAgentSubUserNotFound         = errors.New("agent sub-user not found")
	ErrAgentPricingTemplateNotFound = errors.New("agent pricing template not found")
	ErrAgentPricingTemplateInUse    = errors.New("agent pricing template is in use or default")
	ErrAgentPricingVersionConflict  = errors.New("agent pricing template version conflict")
)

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
	ID                      int64          `json:"id" gorm:"primaryKey"`
	UserID                  int            `json:"user_id" gorm:"not null;uniqueIndex:uk_agents_user_id"`
	Code                    string         `json:"code" gorm:"type:varchar(32);not null;uniqueIndex:uk_agents_code"`
	Name                    string         `json:"name" gorm:"type:varchar(64);not null"`
	Status                  int            `json:"status" gorm:"not null;default:1;index:idx_agents_status"`
	SubdomainPrefix         string         `json:"subdomain_prefix" gorm:"type:varchar(32);not null;uniqueIndex:uk_agents_subdomain_prefix"`
	BrandName               string         `json:"brand_name" gorm:"type:varchar(64);not null;default:''"`
	LogoURL                 string         `json:"logo_url" gorm:"type:varchar(512);not null;default:''"`
	FooterHTML              string         `json:"footer_html" gorm:"type:text"`
	ContactInfo             string         `json:"contact_info" gorm:"type:varchar(255);not null;default:''"`
	DefaultWholesaleRatio   DecimalString  `json:"default_wholesale_ratio" gorm:"type:decimal(18,6);not null;default:1"`
	AllowedModels           StringListJSON `json:"allowed_models" gorm:"type:text"`
	AllowedGroups           StringListJSON `json:"allowed_groups" gorm:"type:text"`
	DefaultSubUserGroup     string         `json:"default_sub_user_group" gorm:"type:varchar(64);not null;default:'default'"`
	DefaultTemplateID       int64          `json:"default_template_id" gorm:"not null;default:0"`
	AllowSelfRegister       int            `json:"allow_self_register" gorm:"not null;default:1"`
	EnforceAPIHostIsolation int            `json:"enforce_api_host_isolation" gorm:"not null;default:0"`
	RegisterWelcomeQuota    int64          `json:"register_welcome_quota" gorm:"type:bigint;not null;default:0"`
	MaxSubUsers             int            `json:"max_sub_users" gorm:"not null;default:500"`
	InitialWalletQuota      int64          `json:"initial_wallet_quota" gorm:"type:bigint;not null;default:0"`
	InitialUsedQuota        int64          `json:"initial_used_quota" gorm:"type:bigint;not null;default:0"`
	Remark                  string         `json:"remark" gorm:"type:varchar(255);not null;default:''"`
	CreatedAt               int64          `json:"created_at" gorm:"type:bigint;not null;index"`
	UpdatedAt               int64          `json:"updated_at" gorm:"type:bigint;not null"`
}

func (Agent) TableName() string {
	return "agents"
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
	)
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

type CreateAgentParams struct {
	// Bind existing user if UserID > 0; otherwise create a new common user with Username & Password.
	UserID                  int
	Username                string
	Password                string
	Email                   string
	Name                    string
	SubdomainPrefix         string
	BrandName               string
	LogoURL                 string
	FooterHTML              string
	ContactInfo             string
	DefaultWholesaleRatio   decimal.Decimal
	AllowedModels           []string
	AllowedGroups           []string
	DefaultSubUserGroup     string
	AllowSelfRegister       int
	EnforceAPIHostIsolation int
	RegisterWelcomeQuota    int64
	MaxSubUsers             int
	Remark                  string
	OperatorUserID          int
	OperatorRole            string
}

func CreateAgentTx(params CreateAgentParams) (*Agent, *User, error) {
	prefix, err := agent_setting.ValidateSubdomainPrefix(params.SubdomainPrefix)
	if err != nil {
		return nil, nil, err
	}
	name := strings.TrimSpace(params.Name)
	if name == "" {
		return nil, nil, errors.New("agent name is required")
	}
	ratio := params.DefaultWholesaleRatio
	if ratio.IsZero() {
		ratio = decimal.NewFromInt(1)
	}
	if ratio.LessThanOrEqual(decimal.Zero) || ratio.GreaterThan(decimal.NewFromInt(100)) {
		return nil, nil, errors.New("default wholesale ratio must be in (0, 100]")
	}
	if params.MaxSubUsers <= 0 {
		params.MaxSubUsers = 500
	}
	if params.RegisterWelcomeQuota < 0 || params.RegisterWelcomeQuota > common.MaxWalletQuota {
		return nil, nil, errors.New("invalid register welcome quota")
	}
	defaultGroup := strings.TrimSpace(params.DefaultSubUserGroup)
	if defaultGroup == "" {
		defaultGroup = "default"
	}
	brandName := strings.TrimSpace(params.BrandName)
	if brandName == "" {
		brandName = name
	}

	now := common.GetTimestamp()
	var createdAgent Agent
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
			if targetUser.Role != common.RoleCommonUser {
				return ErrAgentInvalidUser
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
		} else {
			username := strings.TrimSpace(params.Username)
			if username == "" || len(params.Password) < 8 {
				return errors.New("username and password (at least 8 characters) are required")
			}
			email := NormalizeEmail(params.Email)
			if err := withNormalizedEmailLock(tx, email, func(tx *gorm.DB) error {
				var existCount int64
				if err := tx.Unscoped().Model(&User{}).Where("username = ?", username).Count(&existCount).Error; err != nil {
					return err
				}
				if existCount > 0 {
					return errors.New("username already exists")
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

		initialWallet := int64(targetUser.Quota)
		initialUsed := int64(targetUser.UsedQuota)

		createdAgent = Agent{
			UserID:                  targetUser.Id,
			Code:                    "AG-" + strings.ToUpper(common.GetRandomString(8)),
			Name:                    name,
			Status:                  AgentStatusActive,
			SubdomainPrefix:         prefix,
			BrandName:               brandName,
			LogoURL:                 strings.TrimSpace(params.LogoURL),
			FooterHTML:              params.FooterHTML,
			ContactInfo:             strings.TrimSpace(params.ContactInfo),
			DefaultWholesaleRatio:   FormatDecimalString(ratio),
			AllowedModels:           NormalizeStringList(params.AllowedModels),
			AllowedGroups:           NormalizeStringList(params.AllowedGroups),
			DefaultSubUserGroup:     defaultGroup,
			AllowSelfRegister:       boolInt(params.AllowSelfRegister != 0),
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
			return err
		}

		// Create a canonical code based on ID if preferred, keeping uniqueness guaranteed.
		canonicalCode := "AG-" + strconv.FormatInt(10000+createdAgent.ID, 10)
		if err := tx.Model(&Agent{}).Where("id = ?", createdAgent.ID).Update("code", canonicalCode).Error; err == nil {
			createdAgent.Code = canonicalCode
		}

		// Create default pricing template for this agent (default_markup_ratio = 1.000000).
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
			return err
		}
		createdAgent.DefaultTemplateID = defaultTpl.ID
		if err := tx.Model(&Agent{}).Where("id = ?", createdAgent.ID).Update("default_template_id", defaultTpl.ID).Error; err != nil {
			return err
		}

		// Record initial wallet balance into immutable ledger so reconciliation holds from day 0.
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
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}

	if createdNewUser {
		initAgentUserSidebarConfig(&targetUser)
		_ = updateUserCache(targetUser)
	}
	BumpSyncTopic(SyncTopicAgents)
	return &createdAgent, &targetUser, nil
}

type UpdateAgentParams struct {
	Name                    *string
	Status                  *int
	SubdomainPrefix         *string
	BrandName               *string
	LogoURL                 *string
	FooterHTML              *string
	ContactInfo             *string
	DefaultWholesaleRatio   *decimal.Decimal
	AllowedModels           *[]string
	AllowedGroups           *[]string
	DefaultSubUserGroup     *string
	DefaultTemplateID       *int64
	AllowSelfRegister       *int
	EnforceAPIHostIsolation *int
	RegisterWelcomeQuota    *int64
	MaxSubUsers             *int
	Remark                  *string
}

func UpdateAgentTx(agentID int64, params UpdateAgentParams) (*Agent, *Agent, error) {
	var before Agent
	var after Agent
	now := common.GetTimestamp()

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
				return errors.New("agent name is required")
			}
			after.Name = n
			updates["name"] = n
		}
		if params.Status != nil {
			st := *params.Status
			if st != AgentStatusActive && st != AgentStatusSuspended && st != AgentStatusDisabled {
				return errors.New("invalid agent status")
			}
			after.Status = st
			updates["status"] = st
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
		if params.DefaultWholesaleRatio != nil {
			r := *params.DefaultWholesaleRatio
			if r.LessThanOrEqual(decimal.Zero) || r.GreaterThan(decimal.NewFromInt(100)) {
				return errors.New("default wholesale ratio must be in (0, 100]")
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
		if params.EnforceAPIHostIsolation != nil {
			v := boolInt(*params.EnforceAPIHostIsolation != 0)
			after.EnforceAPIHostIsolation = v
			updates["enforce_api_host_isolation"] = v
		}
		if params.RegisterWelcomeQuota != nil {
			q := *params.RegisterWelcomeQuota
			if q < 0 || q > common.MaxWalletQuota {
				return errors.New("invalid register welcome quota")
			}
			after.RegisterWelcomeQuota = q
			updates["register_welcome_quota"] = q
		}
		if params.MaxSubUsers != nil {
			if *params.MaxSubUsers <= 0 {
				return errors.New("max_sub_users must be positive")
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
