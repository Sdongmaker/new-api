package model

import (
	"crypto/sha256"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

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

	AgentMaxLevel              = 3
	DefaultMaxSubAgents        = 10
	MaxParentAssignedSubAgents = 100

	SyncTopicAgents       = "agents"
	SyncTopicAgentPricing = "agent_pricing"
)

// OnAgentsChanged and OnAgentPricingChanged are optional in-process cache
// invalidation hooks wired by service/ so local snapshots clear immediately
// alongside cross-node BumpSyncTopic broadcasts.
var (
	OnAgentsChanged       func()
	OnAgentPricingChanged func()
)

var (
	ErrAgentNotFound                        = errors.New("agent not found")
	ErrAgentAlreadyExists                   = errors.New("agent already exists for this user")
	ErrAgentSubdomainTaken                  = errors.New("subdomain prefix is already in use")
	ErrAgentNameTaken                       = errors.New("agent name is already in use")
	ErrAgentBrandNameTaken                  = errors.New("brand name is already in use")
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
	ErrAgentMaxLevelExceeded                = errors.New("agent maximum hierarchy level exceeded")
	ErrAgentSubAgentCreationDisabled        = errors.New("agent is not permitted to create sub-agents")
	ErrAgentSubAgentLimitExceeded           = errors.New("agent sub-agent limit exceeded")
	ErrAgentNotDirectParent                 = errors.New("target agent is not a direct child of this agent")
	ErrAgentWhitelistExceedsParent          = errors.New("child agent allowed models or groups must be a subset of parent whitelist")
	ErrAgentWholesaleBelowParent            = errors.New("child wholesale ratio cannot be lower than parent wholesale ratio")
	ErrAgentPrefixRootOnly                  = errors.New("only root administrator can modify an agent's subdomain prefix")
	ErrAgentPlatformFundL1Only              = errors.New("platform funding is only allowed for level-1 agents")
	ErrAgentMaxSubAgentsExceedsParent       = errors.New("child max sub-agents exceeds parent limit")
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
	ParentAgentID           int64            `json:"parent_agent_id" gorm:"type:bigint;not null;default:0;index:idx_agents_parent"`
	RootAgentID             int64            `json:"root_agent_id" gorm:"type:bigint;not null;default:0;index:idx_agents_root"`
	Level                   int              `json:"level" gorm:"type:int;not null;default:1;index:idx_agents_level"`
	AncestorPath            string           `json:"ancestor_path" gorm:"type:varchar(128);not null;default:'';index:idx_agents_ancestor_path"`
	AllowCreateSubAgent     int              `json:"allow_create_sub_agent" gorm:"type:int;not null;default:0"`
	MaxSubAgents            int              `json:"max_sub_agents" gorm:"type:int;not null;default:0"`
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
	DisableSelfOnlineTopUp  int              `json:"-" gorm:"column:disable_self_online_topup;type:int;not null;default:0"`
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

func (a *Agent) AllowsSelfOnlineTopUp() bool {
	return a != nil && a.DisableSelfOnlineTopUp == 0
}

func (a *Agent) EffectiveLevel() int {
	if a == nil || a.Level <= 0 {
		return 1
	}
	return a.Level
}

func (a *Agent) EffectiveRootAgentID() int64 {
	if a == nil {
		return 0
	}
	if a.RootAgentID > 0 {
		return a.RootAgentID
	}
	return a.ID
}

func (a *Agent) EffectiveAncestorPath() string {
	if a == nil {
		return ""
	}
	if a.AncestorPath != "" {
		return a.AncestorPath
	}
	if a.ID > 0 {
		return fmt.Sprintf("/%d/", a.ID)
	}
	return ""
}

func migrateAgentTables() error {
	if err := DB.AutoMigrate(
		&Agent{},
		&AgentSubUser{},
		&AgentPricingTemplate{},
		&AgentPriceRule{},
		&AgentLedger{},
		&AgentProfitRecord{},
		&AgentAuditLog{},
		&AgentApplication{},
	); err != nil {
		return err
	}

	// Safely and idempotently drop legacy single-column unique index uk_apr_source_event_key
	// (replaced by composite uniqueIndex uk_apr_event_agent(source_event_key, agent_id)).
	// Gate HasConstraint/DropConstraint strictly to PostgreSQL: on MySQL 8.0+/8.4,
	// UNIQUE KEYs appear in TABLE_CONSTRAINTS so DropConstraint issues ALTER TABLE ... DROP CONSTRAINT
	// which crashes startup with ERROR 3940. MySQL (all versions) and SQLite go straight through DropIndex.
	isPostgres := DB.Dialector != nil && DB.Dialector.Name() == "postgres"
	if isPostgres && DB.Migrator().HasConstraint(&AgentProfitRecord{}, "uk_apr_source_event_key") {
		if err := DB.Migrator().DropConstraint(&AgentProfitRecord{}, "uk_apr_source_event_key"); err != nil {
			return fmt.Errorf("drop legacy uk_apr_source_event_key constraint: %w", err)
		}
	}
	if DB.Migrator().HasIndex(&AgentProfitRecord{}, "uk_apr_source_event_key") {
		if err := DB.Migrator().DropIndex(&AgentProfitRecord{}, "uk_apr_source_event_key"); err != nil {
			return fmt.Errorf("drop legacy uk_apr_source_event_key index: %w", err)
		}
	}

	// Pure-Go batched idempotent backfill for legacy L1 agents (zero dialect-specific CONCAT/||).
	const backfillBatchSize = 200
	for {
		var legacyIDs []int64
		if err := DB.Model(&Agent{}).
			Where("root_agent_id = 0 OR ancestor_path = '' OR level <= 0").
			Order("id asc").
			Limit(backfillBatchSize).
			Pluck("id", &legacyIDs).Error; err != nil {
			return fmt.Errorf("scan legacy agents for hierarchy backfill: %w", err)
		}
		if len(legacyIDs) == 0 {
			break
		}
		if err := DB.Transaction(func(tx *gorm.DB) error {
			for _, id := range legacyIDs {
				if err := tx.Model(&Agent{}).Where("id = ?", id).Updates(map[string]any{
					"level":           1,
					"parent_agent_id": 0,
					"root_agent_id":   id,
					"ancestor_path":   fmt.Sprintf("/%d/", id),
				}).Error; err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return fmt.Errorf("backfill legacy agents hierarchy: %w", err)
		}
		if len(legacyIDs) < backfillBatchSize {
			break
		}
	}

	// Idempotent backfill for legacy agent_profit_records.source_agent_id (0 UPDATEs on Pass 2).
	var legacyProfitCount int64
	if err := DB.Model(&AgentProfitRecord{}).Where("source_agent_id = 0").Count(&legacyProfitCount).Error; err != nil {
		return fmt.Errorf("count legacy agent_profit_records: %w", err)
	}
	if legacyProfitCount > 0 {
		if err := DB.Model(&AgentProfitRecord{}).
			Where("source_agent_id = 0").
			Update("source_agent_id", gorm.Expr("agent_id")).Error; err != nil {
			return fmt.Errorf("backfill agent_profit_records.source_agent_id: %w", err)
		}
	}

	if err := migrateBotInternalTables(); err != nil {
		return err
	}

	return nil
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

// IntersectAllowedPolicy intersects multiple whitelist layers monotonically.
// Any non-empty layer sets restricted=true; an empty intersection with
// restricted=true is strictly Fail-Close (deny all), never falling back to unrestricted.
func IntersectAllowedPolicy(layers ...[]string) (allowed []string, restricted bool) {
	var current map[string]struct{}
	for _, layer := range layers {
		if len(layer) == 0 {
			continue
		}
		if !restricted {
			restricted = true
			current = make(map[string]struct{}, len(layer))
			for _, item := range layer {
				if v := strings.TrimSpace(item); v != "" {
					current[v] = struct{}{}
				}
			}
			continue
		}
		if len(current) == 0 {
			continue
		}
		next := make(map[string]struct{}, min(len(current), len(layer)))
		for _, item := range layer {
			v := strings.TrimSpace(item)
			if _, ok := current[v]; ok {
				next[v] = struct{}{}
			}
		}
		current = next
	}
	if !restricted {
		return nil, false
	}
	if len(current) == 0 {
		return nil, true
	}
	out := make([]string, 0, len(current))
	for item := range current {
		out = append(out, item)
	}
	slices.Sort(out)
	return out, true
}

// IsSubsetOfPolicy checks whether child is allowed under a parent policy
// (parentAllowed, parentRestricted). Empty child means "inherit parent policy".
// When parentRestricted is true and parentAllowed is empty (Fail-Close), any
// non-empty child is rejected.
func IsSubsetOfPolicy(parentAllowed []string, parentRestricted bool, child []string) bool {
	if !parentRestricted || len(child) == 0 {
		return true
	}
	if len(parentAllowed) == 0 {
		return false
	}
	allowed := make(map[string]struct{}, len(parentAllowed))
	for _, item := range parentAllowed {
		allowed[item] = struct{}{}
	}
	for _, item := range child {
		if _, ok := allowed[item]; !ok {
			return false
		}
	}
	return true
}

// ResolveEffectiveAgentStatus computes the strictest status along an ancestor
// chain: Disabled(3) > Suspended(2) > Active(1).
func ResolveEffectiveAgentStatus(chain []*Agent) int {
	effective := AgentStatusActive
	for _, a := range chain {
		if a == nil {
			continue
		}
		if a.Status == AgentStatusDisabled {
			return AgentStatusDisabled
		}
		if a.Status == AgentStatusSuspended && effective < AgentStatusSuspended {
			effective = AgentStatusSuspended
		}
	}
	return effective
}

// ResolveEffectiveAgentWhitelist computes the monotonic intersection of
// AllowedModels and AllowedGroups across an ancestor chain.
func ResolveEffectiveAgentWhitelist(chain []*Agent) (models []string, modelsRestricted bool, groups []string, groupsRestricted bool) {
	modelLayers := make([][]string, 0, len(chain))
	groupLayers := make([][]string, 0, len(chain))
	for _, a := range chain {
		if a == nil {
			continue
		}
		modelLayers = append(modelLayers, a.AllowedModels)
		groupLayers = append(groupLayers, a.AllowedGroups)
	}
	models, modelsRestricted = IntersectAllowedPolicy(modelLayers...)
	groups, groupsRestricted = IntersectAllowedPolicy(groupLayers...)
	return models, modelsRestricted, groups, groupsRestricted
}

// ResolveEffectiveDefaultWholesaleRatio computes the monotonic default
// wholesale ratio floor along an ancestor chain: max(W1, W2, ...).
func ResolveEffectiveDefaultWholesaleRatio(chain []*Agent) decimal.Decimal {
	floor := decimal.Zero
	for _, a := range chain {
		if a == nil {
			continue
		}
		r, err := a.DefaultWholesaleRatio.Decimal()
		if err != nil || r.LessThanOrEqual(decimal.Zero) {
			r = decimal.NewFromInt(1)
		}
		if r.GreaterThan(floor) {
			floor = r
		}
	}
	if floor.LessThanOrEqual(decimal.Zero) {
		return decimal.NewFromInt(1)
	}
	return floor
}

// ParseAncestorPathIDs extracts ordered agent IDs from a materialized path
// such as "/10/25/42/".
func ParseAncestorPathIDs(path string) []int64 {
	trimmed := strings.Trim(strings.TrimSpace(path), "/")
	if trimmed == "" {
		return nil
	}
	var ids []int64
	seen := make(map[int64]struct{}, AgentMaxLevel)
	for seg := range strings.SplitSeq(trimmed, "/") {
		id, err := strconv.ParseInt(strings.TrimSpace(seg), 10, 64)
		if err != nil || id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids
}

// GetAgentAncestorChain returns the ordered ancestor chain [L1], [L1, L2], or
// [L1, L2, L3] for agentID using materialized AncestorPath and a single IN query
// (zero recursive CTEs; 100% SQLite, MySQL >= 5.7.8, and PostgreSQL >= 9.6 safe).
func GetAgentAncestorChain(txOrDB *gorm.DB, agentID int64) ([]*Agent, error) {
	if agentID <= 0 {
		return nil, ErrAgentNotFound
	}
	db := txOrDB
	if db == nil {
		db = DB
	}
	if db == nil {
		return nil, ErrAgentNotFound
	}
	var target Agent
	if err := db.Where("id = ?", agentID).First(&target).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAgentNotFound
		}
		return nil, err
	}
	ids := ParseAncestorPathIDs(target.AncestorPath)
	if len(ids) == 0 || (len(ids) == 1 && ids[0] == target.ID) {
		if target.ParentAgentID == 0 {
			return []*Agent{&target}, nil
		}
		// Defensive fallback if AncestorPath was unpopulated on a non-root row.
		ids = []int64{target.ID}
		curParent := target.ParentAgentID
		for range AgentMaxLevel - 1 {
			if curParent <= 0 {
				break
			}
			var parent Agent
			if err := db.Where("id = ?", curParent).First(&parent).Error; err != nil {
				return nil, err
			}
			ids = append(ids, parent.ID)
			curParent = parent.ParentAgentID
		}
	} else if !slices.Contains(ids, target.ID) {
		ids = append(ids, target.ID)
	}

	var rows []*Agent
	if err := db.Where("id IN ?", ids).Order("level asc, id asc").Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrAgentNotFound
	}
	return rows, nil
}

// ListDescendantAgents returns all descendant agents of agent (excluding agent
// itself) ordered by level ASC, id ASC without recursive CTEs.
func ListDescendantAgents(txOrDB *gorm.DB, agent *Agent) ([]*Agent, error) {
	if agent == nil || agent.ID <= 0 {
		return nil, nil
	}
	if agent.EffectiveLevel() >= AgentMaxLevel {
		return nil, nil
	}
	db := txOrDB
	if db == nil {
		db = DB
	}
	if db == nil {
		return nil, nil
	}
	var rows []*Agent
	if agent.EffectiveLevel() == 1 {
		if err := db.Where("root_agent_id = ? AND id <> ?", agent.ID, agent.ID).
			Order("level asc, id asc").
			Find(&rows).Error; err != nil {
			return nil, err
		}
		return rows, nil
	}
	pathPrefix := agent.EffectiveAncestorPath() + "%"
	if err := db.Where("ancestor_path LIKE ? AND id <> ?", pathPrefix, agent.ID).
		Order("level asc, id asc").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// ListAgentTree returns all agents belonging to the L1 rootAgentID tree
// (including L1 itself), ordered by level ASC, id ASC.
func ListAgentTree(txOrDB *gorm.DB, rootAgentID int64) ([]*Agent, error) {
	if rootAgentID <= 0 {
		return nil, ErrAgentNotFound
	}
	db := txOrDB
	if db == nil {
		db = DB
	}
	if db == nil {
		return nil, ErrAgentNotFound
	}
	var rows []*Agent
	if err := db.Where("root_agent_id = ?", rootAgentID).
		Order("level asc, id asc").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// ListDirectChildAgents returns direct child agents of parentAgentID ordered by id ASC.
func ListDirectChildAgents(txOrDB *gorm.DB, parentAgentID int64) ([]*Agent, error) {
	if parentAgentID <= 0 {
		return nil, nil
	}
	db := txOrDB
	if db == nil {
		db = DB
	}
	if db == nil {
		return nil, nil
	}
	var rows []*Agent
	if err := db.Where("parent_agent_id = ?", parentAgentID).
		Order("id asc").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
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
	Status        int
	Keyword       string
	Level         int
	ParentAgentID int64
	RootAgentID   int64
}

func ListAgents(filter AgentListFilter, startIdx, num int) ([]*Agent, int64, error) {
	tx := DB.Model(&Agent{})
	if filter.Status > 0 {
		tx = tx.Where("status = ?", filter.Status)
	}
	if filter.Level > 0 {
		tx = tx.Where("level = ?", filter.Level)
	}
	if filter.ParentAgentID > 0 {
		tx = tx.Where("parent_agent_id = ?", filter.ParentAgentID)
	}
	if filter.RootAgentID > 0 {
		tx = tx.Where("root_agent_id = ?", filter.RootAgentID)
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
	Username            string
	WalletQuota         int64
	SubUserCount        int64
	DirectSubAgentCount int64
	PendingProfitQuota  int64
	SettledProfitQuota  int64
	ParentCode          string
	ParentName          string
	EffectiveStatus     int
}

// AgentChildParentMetric aggregates parent-scoped metrics for each direct child
// agent in bulk (net transferred quota for anti-cashout recall cap, plus override
// profits earned by parentAgentID from each child subtree).
type AgentChildParentMetric struct {
	NetTransferredQuota   int64
	SettledOverrideProfit int64
	PendingOverrideProfit int64
}

func BatchGetAgentStats(agents []*Agent) map[int64]AgentBatchStat {
	stats := make(map[int64]AgentBatchStat, len(agents))
	if len(agents) == 0 || DB == nil {
		return stats
	}
	agentIDs := make([]int64, 0, len(agents))
	userIDs := make([]int, 0, len(agents))
	agentByUserID := make(map[int]int64, len(agents))
	ancestorIDSet := make(map[int64]struct{}, len(agents)*2)
	for _, a := range agents {
		if a == nil {
			continue
		}
		agentIDs = append(agentIDs, a.ID)
		userIDs = append(userIDs, a.UserID)
		agentByUserID[a.UserID] = a.ID
		stats[a.ID] = AgentBatchStat{EffectiveStatus: a.Status}
		if a.ParentAgentID > 0 {
			ancestorIDSet[a.ParentAgentID] = struct{}{}
		}
		for _, ancID := range ParseAncestorPathIDs(a.AncestorPath) {
			ancestorIDSet[ancID] = struct{}{}
		}
	}
	if len(agentIDs) == 0 {
		return stats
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

	var childAgentRows []struct {
		ParentAgentID int64
		Cnt           int64
	}
	if err := DB.Model(&Agent{}).
		Select("parent_agent_id, COUNT(*) AS cnt").
		Where("parent_agent_id IN ?", agentIDs).
		Group("parent_agent_id").
		Scan(&childAgentRows).Error; err == nil {
		for _, r := range childAgentRows {
			s := stats[r.ParentAgentID]
			s.DirectSubAgentCount = r.Cnt
			stats[r.ParentAgentID] = s
		}
	}

	if len(ancestorIDSet) > 0 {
		ancestorIDs := make([]int64, 0, len(ancestorIDSet))
		for id := range ancestorIDSet {
			ancestorIDs = append(ancestorIDs, id)
		}
		var ancRows []struct {
			ID     int64
			Code   string
			Name   string
			Status int
		}
		if err := DB.Model(&Agent{}).
			Select("id, code, name, status").
			Where("id IN ?", ancestorIDs).
			Scan(&ancRows).Error; err == nil {
			ancByID := make(map[int64]struct {
				Code   string
				Name   string
				Status int
			}, len(ancRows))
			for _, r := range ancRows {
				ancByID[r.ID] = struct {
					Code   string
					Name   string
					Status int
				}{Code: r.Code, Name: r.Name, Status: r.Status}
			}
			for _, a := range agents {
				if a == nil {
					continue
				}
				s := stats[a.ID]
				if a.ParentAgentID > 0 {
					if p, ok := ancByID[a.ParentAgentID]; ok {
						s.ParentCode = p.Code
						s.ParentName = p.Name
					}
				}
				effStatus := a.Status
				for _, ancID := range ParseAncestorPathIDs(a.AncestorPath) {
					if anc, ok := ancByID[ancID]; ok {
						if anc.Status == AgentStatusDisabled {
							effStatus = AgentStatusDisabled
							break
						}
						if anc.Status == AgentStatusSuspended && effStatus < AgentStatusSuspended {
							effStatus = AgentStatusSuspended
						}
					}
				}
				s.EffectiveStatus = effStatus
				stats[a.ID] = s
			}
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

func BatchGetChildAgentParentMetrics(parentAgentID int64, children []*Agent) map[int64]AgentChildParentMetric {
	metrics := make(map[int64]AgentChildParentMetric, len(children))
	if parentAgentID <= 0 || len(children) == 0 || DB == nil {
		return metrics
	}
	childIDs := make([]int64, 0, len(children))
	for _, c := range children {
		if c != nil {
			childIDs = append(childIDs, c.ID)
			metrics[c.ID] = AgentChildParentMetric{}
		}
	}
	if len(childIDs) == 0 {
		return metrics
	}

	var netRows []struct {
		RelatedAgentID int64
		NetAmount      int64
	}
	if err := DB.Model(&AgentLedger{}).
		Select(
			"related_agent_id, COALESCE(SUM(CASE WHEN type = ? THEN amount ELSE 0 END), 0) - COALESCE(SUM(CASE WHEN type = ? THEN amount ELSE 0 END), 0) AS net_amount",
			AgentLedgerTypeTransferToSubAgent, AgentLedgerTypeRecallFromSubAgent,
		).
		Where("agent_id = ? AND related_agent_id IN ?", parentAgentID, childIDs).
		Group("related_agent_id").
		Scan(&netRows).Error; err == nil {
		for _, r := range netRows {
			m := metrics[r.RelatedAgentID]
			m.NetTransferredQuota = r.NetAmount
			metrics[r.RelatedAgentID] = m
		}
	}

	var profitRows []struct {
		ChildAgentID int64
		Status       string
		ProfitSum    int64
	}
	if err := DB.Model(&AgentProfitRecord{}).
		Select("child_agent_id, status, COALESCE(SUM(profit_quota), 0) AS profit_sum").
		Where("agent_id = ? AND is_leaf_hop = 0 AND child_agent_id IN ? AND status IN ?",
			parentAgentID, childIDs, []string{AgentProfitStatusPending, AgentProfitStatusSettled}).
		Group("child_agent_id, status").
		Scan(&profitRows).Error; err == nil {
		for _, r := range profitRows {
			m := metrics[r.ChildAgentID]
			switch r.Status {
			case AgentProfitStatusSettled:
				m.SettledOverrideProfit = r.ProfitSum
			case AgentProfitStatusPending:
				m.PendingOverrideProfit = r.ProfitSum
			}
			metrics[r.ChildAgentID] = m
		}
	}
	return metrics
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
	ParentAgent                   *Agent
	AllowCreateSubAgent           *int
	MaxSubAgents                  *int
	DefaultWholesaleRatio         decimal.Decimal
	DefaultWholesaleRatioExplicit bool
	AllowedModels                 []string
	AllowedGroups                 []string
	DefaultSubUserGroup           string
	AllowSelfRegister             int
	AllowSubOnlineTopUp           *bool
	AllowSelfOnlineTopUp          *bool
	EnforceAPIHostIsolation       int
	RegisterWelcomeQuota          int64
	MaxSubUsers                   int
	Remark                        string
	OperatorUserID                int
	OperatorRole                  string
}

const (
	AgentPendingOrderShortTTLSeconds int64 = 7200  // 2 hours: epay, waffo, waffo_pancake, legacy empty provider
	AgentPendingOrderMaxTTLSeconds   int64 = 86400 // 24 hours: stripe, creem, and fail-closed default for unknown providers
)

// AgentPendingOrderTTLSeconds returns the active blocking window (in seconds)
// for a pending top-up or subscription order of the given payment provider.
func AgentPendingOrderTTLSeconds(provider string) int64 {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case PaymentProviderEpay, PaymentProviderWaffo, PaymentProviderWaffoPancake, "":
		return AgentPendingOrderShortTTLSeconds
	case PaymentProviderStripe, PaymentProviderCreem:
		return AgentPendingOrderMaxTTLSeconds
	default:
		return AgentPendingOrderMaxTTLSeconds
	}
}

// AgentPendingOrdersSummary captures active (within provider TTL) pending orders
// that currently block a user from becoming an agent.
type AgentPendingOrdersSummary struct {
	ActiveTopUpCount             int
	ActiveSubscriptionOrderCount int
	BlockingUntil                int64
}

func inspectUserActivePendingOrdersTx(tx *gorm.DB, userID int, now int64) (*AgentPendingOrdersSummary, error) {
	summary := &AgentPendingOrdersSummary{}
	if userID <= 0 {
		return summary, nil
	}
	minCreateTime := max(int64(1), now-AgentPendingOrderMaxTTLSeconds)

	if tx.Migrator().HasTable(&TopUp{}) {
		var topUpRows []struct {
			PaymentProvider string
			CreateTime      int64
		}
		if err := tx.Model(&TopUp{}).
			Select("payment_provider, create_time").
			Where("user_id = ? AND status = ? AND create_time >= ?", userID, common.TopUpStatusPending, minCreateTime).
			Scan(&topUpRows).Error; err != nil {
			return nil, err
		}
		for _, row := range topUpRows {
			if row.CreateTime <= 0 {
				continue
			}
			expiresAt := row.CreateTime + AgentPendingOrderTTLSeconds(row.PaymentProvider)
			if expiresAt > now {
				summary.ActiveTopUpCount++
				summary.BlockingUntil = max(summary.BlockingUntil, expiresAt)
			}
		}
	}

	if tx.Migrator().HasTable(&SubscriptionOrder{}) {
		var subOrderRows []struct {
			PaymentProvider string
			CreateTime      int64
		}
		if err := tx.Model(&SubscriptionOrder{}).
			Select("payment_provider, create_time").
			Where("user_id = ? AND status = ? AND create_time >= ?", userID, common.TopUpStatusPending, minCreateTime).
			Scan(&subOrderRows).Error; err != nil {
			return nil, err
		}
		for _, row := range subOrderRows {
			if row.CreateTime <= 0 {
				continue
			}
			expiresAt := row.CreateTime + AgentPendingOrderTTLSeconds(row.PaymentProvider)
			if expiresAt > now {
				summary.ActiveSubscriptionOrderCount++
				summary.BlockingUntil = max(summary.BlockingUntil, expiresAt)
			}
		}
	}

	return summary, nil
}

// expireStaleUserPendingOrdersTx marks only stale (past provider TTL or malformed
// create_time <= 0) pending orders belonging to userID as expired. Active
// in-window pending orders, non-pending rows, and other users' rows are never touched.
// Table order strictly follows subscription_orders -> top_ups (ordered by id asc).
func expireStaleUserPendingOrdersTx(tx *gorm.DB, userID int, now int64) error {
	if userID <= 0 {
		return nil
	}

	if tx.Migrator().HasTable(&SubscriptionOrder{}) {
		var rows []struct {
			ID              int
			PaymentProvider string
			CreateTime      int64
		}
		if err := tx.Model(&SubscriptionOrder{}).
			Select("id, payment_provider, create_time").
			Where("user_id = ? AND status = ?", userID, common.TopUpStatusPending).
			Order("id asc").
			Scan(&rows).Error; err != nil {
			return err
		}
		var staleIDs []int
		for _, row := range rows {
			if row.CreateTime <= 0 || row.CreateTime+AgentPendingOrderTTLSeconds(row.PaymentProvider) <= now {
				staleIDs = append(staleIDs, row.ID)
			}
		}
		for chunk := range slices.Chunk(staleIDs, 500) {
			if err := tx.Model(&SubscriptionOrder{}).
				Where("id IN ? AND user_id = ? AND status = ?", chunk, userID, common.TopUpStatusPending).
				Update("status", common.TopUpStatusExpired).Error; err != nil {
				return err
			}
		}
	}

	if tx.Migrator().HasTable(&TopUp{}) {
		var rows []struct {
			ID              int
			PaymentProvider string
			CreateTime      int64
		}
		if err := tx.Model(&TopUp{}).
			Select("id, payment_provider, create_time").
			Where("user_id = ? AND status = ?", userID, common.TopUpStatusPending).
			Order("id asc").
			Scan(&rows).Error; err != nil {
			return err
		}
		var staleIDs []int
		for _, row := range rows {
			if row.CreateTime <= 0 || row.CreateTime+AgentPendingOrderTTLSeconds(row.PaymentProvider) <= now {
				staleIDs = append(staleIDs, row.ID)
			}
		}
		for chunk := range slices.Chunk(staleIDs, 500) {
			if err := tx.Model(&TopUp{}).
				Where("id IN ? AND user_id = ? AND status = ?", chunk, userID, common.TopUpStatusPending).
				Update("status", common.TopUpStatusExpired).Error; err != nil {
				return err
			}
		}
	}

	return nil
}

// checkExistingUserNonPendingEligibilityTx verifies all non-pending-order
// identity and accounting preconditions for targetUser to become an agent.
func checkExistingUserNonPendingEligibilityTx(tx *gorm.DB, targetUser *User, now int64) error {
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
	// P0-5: reject binding users with active subscriptions or in-progress async tasks.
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

// checkExistingUserAgentEligibilityTx verifies that targetUser satisfies all
// platform identity and accounting preconditions to become an agent.
// Non-pending-order blockers are always checked before pending orders.
func checkExistingUserAgentEligibilityTx(tx *gorm.DB, targetUser *User, now int64) error {
	if err := checkExistingUserNonPendingEligibilityTx(tx, targetUser, now); err != nil {
		return err
	}
	summary, err := inspectUserActivePendingOrdersTx(tx, targetUser.Id, now)
	if err != nil {
		return err
	}
	if summary.ActiveTopUpCount > 0 {
		return ErrAgentUserHasPendingTopUp
	}
	if summary.ActiveSubscriptionOrderCount > 0 {
		return ErrAgentUserHasPendingSubscriptionOrder
	}
	return nil
}

// createAgentEntityForUserTx creates an Agent row, its default pricing template,
// and its day-0 initial balance ledger inside an active transaction where
// targetUser has already been locked and validated.
func createAgentEntityForUserTx(tx *gorm.DB, targetUser *User, params CreateAgentParams, prefix string, ratio decimal.Decimal, name string, brandName string, defaultGroup string, now int64) (*Agent, error) {
	level := 1
	var parentAgentID int64
	var rootAgentID int64
	if params.ParentAgent != nil {
		if params.ParentAgent.EffectiveLevel() >= AgentMaxLevel {
			return nil, ErrAgentMaxLevelExceeded
		}
		level = params.ParentAgent.EffectiveLevel() + 1
		parentAgentID = params.ParentAgent.ID
		rootAgentID = params.ParentAgent.EffectiveRootAgentID()
	}

	if params.MaxSubAgents != nil && *params.MaxSubAgents < 0 {
		return nil, newAgentValidationError("Max sub-agents cannot be negative")
	}
	allowCreateSubAgent := 0
	maxSubAgents := 0
	if level < AgentMaxLevel {
		if params.AllowCreateSubAgent != nil && *params.AllowCreateSubAgent != 0 {
			allowCreateSubAgent = 1
			if params.MaxSubAgents != nil && *params.MaxSubAgents > 0 {
				maxSubAgents = *params.MaxSubAgents
			} else {
				maxSubAgents = DefaultMaxSubAgents
			}
		} else if params.MaxSubAgents != nil && *params.MaxSubAgents > 0 {
			maxSubAgents = *params.MaxSubAgents
		}
	}

	initialWallet := int64(targetUser.Quota)
	initialUsed := int64(targetUser.UsedQuota)
	disableSubOnlineTopUp := 0
	if params.AllowSubOnlineTopUp != nil && !*params.AllowSubOnlineTopUp {
		disableSubOnlineTopUp = 1
	}
	disableSelfOnlineTopUp := 0
	if params.AllowSelfOnlineTopUp != nil && !*params.AllowSelfOnlineTopUp {
		disableSelfOnlineTopUp = 1
	}

	createdAgent := Agent{
		UserID:                  targetUser.Id,
		Code:                    "AG-" + strings.ToUpper(common.GetRandomString(8)),
		Name:                    name,
		Status:                  AgentStatusActive,
		ParentAgentID:           parentAgentID,
		RootAgentID:             rootAgentID,
		Level:                   level,
		AncestorPath:            "",
		AllowCreateSubAgent:     allowCreateSubAgent,
		MaxSubAgents:            maxSubAgents,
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
		DisableSelfOnlineTopUp:  disableSelfOnlineTopUp,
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
	var ancestorPath string
	if params.ParentAgent == nil {
		rootAgentID = createdAgent.ID
		ancestorPath = fmt.Sprintf("/%d/", createdAgent.ID)
	} else {
		ancestorPath = fmt.Sprintf("%s%d/", params.ParentAgent.EffectiveAncestorPath(), createdAgent.ID)
	}
	if err := tx.Model(&Agent{}).Where("id = ?", createdAgent.ID).Updates(map[string]any{
		"code":            canonicalCode,
		"level":           level,
		"parent_agent_id": parentAgentID,
		"root_agent_id":   rootAgentID,
		"ancestor_path":   ancestorPath,
	}).Error; err != nil {
		return nil, err
	}
	createdAgent.Code = canonicalCode
	createdAgent.Level = level
	createdAgent.ParentAgentID = parentAgentID
	createdAgent.RootAgentID = rootAgentID
	createdAgent.AncestorPath = ancestorPath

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

var (
	sqliteAgentUniquenessMu     sync.Mutex
	errRetryAgentUniquenessLock = errors.New("retry agent uniqueness lock")
)

func normalizeAgentUniqueText(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

func effectiveAgentBrandLower(brandName, name string) string {
	if b := normalizeAgentUniqueText(brandName); b != "" {
		return b
	}
	return normalizeAgentUniqueText(name)
}

func buildAgentUniquenessLockKeys(prefix, name, effectiveBrand string) []string {
	keys := make([]string, 0, 3)
	if p := normalizeAgentUniqueText(prefix); p != "" {
		keys = append(keys, "prefix:"+p)
	}
	if n := normalizeAgentUniqueText(name); n != "" {
		keys = append(keys, "name:"+n)
	}
	if b := normalizeAgentUniqueText(effectiveBrand); b != "" {
		keys = append(keys, "brand:"+b)
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

func hasAllLockKeys(held, required []string) bool {
	for _, req := range required {
		if !slices.Contains(held, req) {
			return false
		}
	}
	return true
}

// withAgentUniquenessLockTx executes fn inside a transaction while holding
// deterministic, canonically sorted uniqueness locks across SQLite, MySQL, and
// PostgreSQL until strictly after COMMIT/ROLLBACK (zero deadlocks, zero TOCTOU).
// Global lock order: uniqueness_locks(sorted) -> agent_applications -> agents(id ASC) -> users(id ASC).
func withAgentUniquenessLockTx(keys []string, fn func(tx *gorm.DB) error) error {
	if len(keys) == 0 || DB == nil || DB.Dialector == nil {
		return DB.Transaction(fn)
	}
	sortedKeys := slices.Clone(keys)
	slices.Sort(sortedKeys)
	sortedKeys = slices.Compact(sortedKeys)

	switch DB.Dialector.Name() {
	case "postgres":
		lockIDs := make([]int64, 0, len(sortedKeys))
		for _, k := range sortedKeys {
			h := fnv.New64a()
			_, _ = h.Write([]byte("agent_uniq:" + k))
			lockIDs = append(lockIDs, int64(h.Sum64()))
		}
		slices.Sort(lockIDs)
		lockIDs = slices.Compact(lockIDs)
		return DB.Transaction(func(tx *gorm.DB) error {
			for _, id := range lockIDs {
				if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", id).Error; err != nil {
					return err
				}
			}
			return fn(tx)
		})
	case "mysql":
		lockNames := make([]string, 0, len(sortedKeys))
		for _, k := range sortedKeys {
			sum := sha256.Sum256([]byte(k))
			lockNames = append(lockNames, "agent_uniq:"+hex.EncodeToString(sum[:])[:32])
		}
		slices.Sort(lockNames)
		lockNames = slices.Compact(lockNames)
		return DB.Connection(func(conn *gorm.DB) error {
			acquired := make([]string, 0, len(lockNames))
			defer func() {
				for i := len(acquired) - 1; i >= 0; i-- {
					_ = conn.Exec("SELECT RELEASE_LOCK(?)", acquired[i]).Error
				}
			}()
			for _, lockName := range lockNames {
				var got *int
				if err := conn.Raw("SELECT GET_LOCK(?, 10)", lockName).Scan(&got).Error; err != nil {
					return err
				}
				if got == nil || *got != 1 {
					return fmt.Errorf("failed to acquire agent uniqueness lock")
				}
				acquired = append(acquired, lockName)
			}
			return conn.Transaction(fn)
		})
	default:
		sqliteAgentUniquenessMu.Lock()
		defer sqliteAgentUniquenessMu.Unlock()
		return DB.Transaction(fn)
	}
}

func checkAgentNameConflictTx(tx *gorm.DB, name string, excludeAgentID int64) error {
	norm := normalizeAgentUniqueText(name)
	if norm == "" {
		return nil
	}
	var count int64
	q := tx.Model(&Agent{}).Where("LOWER(name) = ?", norm)
	if excludeAgentID > 0 {
		q = q.Where("id <> ?", excludeAgentID)
	}
	if err := q.Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return ErrAgentNameTaken
	}
	return nil
}

func checkAgentBrandNameConflictTx(tx *gorm.DB, effectiveBrand string, excludeAgentID int64) error {
	norm := normalizeAgentUniqueText(effectiveBrand)
	if norm == "" {
		return nil
	}
	var count int64
	q := tx.Model(&Agent{}).Where("LOWER(CASE WHEN brand_name <> '' THEN brand_name ELSE name END) = ?", norm)
	if excludeAgentID > 0 {
		q = q.Where("id <> ?", excludeAgentID)
	}
	if err := q.Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return ErrAgentBrandNameTaken
	}
	return nil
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
	if utf8.RuneCountInString(name) > 64 {
		return nil, nil, newAgentValidationError("Agent name exceeds the maximum allowed length")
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
	if utf8.RuneCountInString(brandName) > 64 {
		return nil, nil, newAgentValidationError("Brand name exceeds the maximum allowed length")
	}
	if brandName == "" {
		brandName = name
	}

	now := common.GetTimestamp()
	var createdAgent *Agent
	var targetUser User
	createdNewUser := false

	lockKeys := buildAgentUniquenessLockKeys(prefix, name, brandName)
	err = withAgentUniquenessLockTx(lockKeys, func(tx *gorm.DB) error {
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
			if err := expireStaleUserPendingOrdersTx(tx, targetUser.Id, now); err != nil {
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
	notifyAgentsChanged(false)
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
	AllowSelfOnlineTopUp    *bool
	AllowCreateSubAgent     *int
	MaxSubAgents            *int
	EnforceAPIHostIsolation *int
	RegisterWelcomeQuota    *int64
	MaxSubUsers             *int
	Remark                  *string
	// ParentGovernanceAgentID, when > 0, enforces direct-parent ownership,
	// active parent ancestor chain, AllowCreateSubAgent revocation checks, and
	// bounded max_sub_agents (<= min(parent.MaxSubAgents, MaxParentAssignedSubAgents))
	// atomically under agents(id ASC) row locks inside the update transaction.
	ParentGovernanceAgentID int64
}

func UpdateAgentTx(agentID int64, params UpdateAgentParams) (*Agent, *Agent, error) {
	before, after, _, err := UpdateAgentTxWithAffected(agentID, params)
	return before, after, err
}

// UpdateAgentTxWithAffected updates an agent atomically and, when transitioning
// to Disabled, cascades session revocation and token cache invalidation across
// the entire descendant subtree (all descendant agents and all their sub-users),
// returning the deduplicated list of affected user IDs.
func UpdateAgentTxWithAffected(agentID int64, params UpdateAgentParams) (*Agent, *Agent, []int, error) {
	var before Agent
	var after Agent
	now := common.GetTimestamp()
	revokeUserIDs := []int{}

	var validatedPrefix string
	if params.SubdomainPrefix != nil {
		p, err := agent_setting.ValidateSubdomainPrefix(*params.SubdomainPrefix)
		if err != nil {
			return nil, nil, nil, err
		}
		validatedPrefix = p
	}
	if params.Name != nil {
		n := strings.TrimSpace(*params.Name)
		if n == "" {
			return nil, nil, nil, newAgentValidationError("Agent name is required")
		}
		if utf8.RuneCountInString(n) > 64 {
			return nil, nil, nil, newAgentValidationError("Agent name exceeds the maximum allowed length")
		}
	}
	if params.BrandName != nil && utf8.RuneCountInString(strings.TrimSpace(*params.BrandName)) > 64 {
		return nil, nil, nil, newAgentValidationError("Brand name exceeds the maximum allowed length")
	}

	needsUniquenessCheck := params.SubdomainPrefix != nil || params.Name != nil || params.BrandName != nil
	var err error
	for attempt := range 3 {
		revokeUserIDs = revokeUserIDs[:0]
		var lockKeys []string
		if needsUniquenessCheck {
			var probe Agent
			if probeErr := DB.Select("id, name, brand_name, subdomain_prefix").Where("id = ?", agentID).First(&probe).Error; probeErr != nil {
				if errors.Is(probeErr, gorm.ErrRecordNotFound) {
					return nil, nil, nil, ErrAgentNotFound
				}
				return nil, nil, nil, probeErr
			}
			var probePrefix, probeName, probeEffBrand string
			if params.SubdomainPrefix != nil && validatedPrefix != probe.SubdomainPrefix {
				probePrefix = validatedPrefix
			}
			candidateName := probe.Name
			if params.Name != nil {
				candidateName = strings.TrimSpace(*params.Name)
				if normalizeAgentUniqueText(candidateName) != normalizeAgentUniqueText(probe.Name) {
					probeName = candidateName
				}
			}
			candidateBrand := probe.BrandName
			if params.BrandName != nil {
				candidateBrand = strings.TrimSpace(*params.BrandName)
			}
			if params.Name != nil || params.BrandName != nil {
				beforeEff := effectiveAgentBrandLower(probe.BrandName, probe.Name)
				afterEff := effectiveAgentBrandLower(candidateBrand, candidateName)
				if afterEff != "" && afterEff != beforeEff {
					probeEffBrand = afterEff
				}
			}
			lockKeys = buildAgentUniquenessLockKeys(probePrefix, probeName, probeEffBrand)
		}

		err = withAgentUniquenessLockTx(lockKeys, func(tx *gorm.DB) error {
			var govParent *Agent
			if params.ParentGovernanceAgentID > 0 {
				if params.ParentGovernanceAgentID == agentID {
					return ErrAgentNotDirectParent
				}
				var parentProbe Agent
				if err := tx.Where("id = ?", params.ParentGovernanceAgentID).First(&parentProbe).Error; err != nil {
					if errors.Is(err, gorm.ErrRecordNotFound) {
						return ErrAgentNotFound
					}
					return err
				}
				lockIDs := ParseAncestorPathIDs(parentProbe.AncestorPath)
				lockIDs = append(lockIDs, params.ParentGovernanceAgentID, agentID)
				slices.Sort(lockIDs)
				lockIDs = slices.Compact(lockIDs)

				var lockedAgents []Agent
				if err := lockForUpdate(tx).Where("id IN ?", lockIDs).Order("id asc").Find(&lockedAgents).Error; err != nil {
					return err
				}
				parentChain := make([]*Agent, 0, len(lockedAgents))
				foundTarget := false
				for i := range lockedAgents {
					a := &lockedAgents[i]
					switch a.ID {
					case agentID:
						before = *a
						foundTarget = true
					case params.ParentGovernanceAgentID:
						govParent = a
						parentChain = append(parentChain, a)
					default:
						parentChain = append(parentChain, a)
					}
				}
				if !foundTarget || govParent == nil {
					return ErrAgentNotFound
				}
				if before.ParentAgentID != govParent.ID {
					return ErrAgentNotDirectParent
				}
				if ResolveEffectiveAgentStatus(parentChain) != AgentStatusActive {
					return ErrAgentInactive
				}
			} else {
				if err := lockForUpdate(tx).Where("id = ?", agentID).First(&before).Error; err != nil {
					if errors.Is(err, gorm.ErrRecordNotFound) {
						return ErrAgentNotFound
					}
					return err
				}
			}
			after = before
			updates := map[string]any{
				"updated_at": now,
			}

			var reqPrefix, reqName, reqEffBrand string
			if params.Name != nil {
				n := strings.TrimSpace(*params.Name)
				if normalizeAgentUniqueText(n) != normalizeAgentUniqueText(before.Name) {
					reqName = n
				}
				after.Name = n
				updates["name"] = n
			}
			if params.BrandName != nil {
				b := strings.TrimSpace(*params.BrandName)
				after.BrandName = b
				updates["brand_name"] = after.BrandName
			}
			if params.SubdomainPrefix != nil && validatedPrefix != before.SubdomainPrefix {
				reqPrefix = validatedPrefix
				after.SubdomainPrefix = validatedPrefix
				updates["subdomain_prefix"] = validatedPrefix
			}
			if params.Name != nil || params.BrandName != nil {
				beforeEffBrand := effectiveAgentBrandLower(before.BrandName, before.Name)
				afterEffBrand := effectiveAgentBrandLower(after.BrandName, after.Name)
				if afterEffBrand != "" && afterEffBrand != beforeEffBrand {
					reqEffBrand = afterEffBrand
				}
			}
			requiredKeys := buildAgentUniquenessLockKeys(reqPrefix, reqName, reqEffBrand)
			if !hasAllLockKeys(lockKeys, requiredKeys) {
				return errRetryAgentUniquenessLock
			}
			if reqPrefix != "" {
				var count int64
				if err := tx.Model(&Agent{}).Where("subdomain_prefix = ? AND id <> ?", reqPrefix, agentID).Count(&count).Error; err != nil {
					return err
				}
				if count > 0 {
					return ErrAgentSubdomainTaken
				}
			}
			if reqName != "" {
				if err := checkAgentNameConflictTx(tx, reqName, agentID); err != nil {
					return err
				}
			}
			if reqEffBrand != "" {
				if err := checkAgentBrandNameConflictTx(tx, reqEffBrand, agentID); err != nil {
					return err
				}
			}
			if params.Status != nil {
				st := *params.Status
				if st != AgentStatusActive && st != AgentStatusSuspended && st != AgentStatusDisabled {
					return newAgentValidationError("Invalid agent status")
				}
				after.Status = st
				updates["status"] = st
				if st == AgentStatusDisabled && before.Status != AgentStatusDisabled {
					seenUsers := map[int]struct{}{before.UserID: {}}
					revokeUserIDs = append(revokeUserIDs, before.UserID)
					affectedAgentIDs := []int64{before.ID}

					descendants, descErr := ListDescendantAgents(tx, &before)
					if descErr != nil {
						return descErr
					}
					if len(descendants) > 0 {
						descIDs := make([]int64, 0, len(descendants))
						for _, d := range descendants {
							if d == nil {
								continue
							}
							if d.ID > before.ID {
								descIDs = append(descIDs, d.ID)
							} else if d.ID != before.ID {
								affectedAgentIDs = append(affectedAgentIDs, d.ID)
								if _, ok := seenUsers[d.UserID]; !ok {
									seenUsers[d.UserID] = struct{}{}
									revokeUserIDs = append(revokeUserIDs, d.UserID)
								}
							}
						}
						if len(descIDs) > 0 {
							slices.Sort(descIDs)
							var lockedDesc []Agent
							if err := lockForUpdate(tx).Where("id IN ?", descIDs).Order("id asc").Find(&lockedDesc).Error; err != nil {
								return err
							}
							for i := range lockedDesc {
								d := lockedDesc[i]
								affectedAgentIDs = append(affectedAgentIDs, d.ID)
								if _, ok := seenUsers[d.UserID]; !ok {
									seenUsers[d.UserID] = struct{}{}
									revokeUserIDs = append(revokeUserIDs, d.UserID)
								}
							}
						}
					}

					var subIDs []int
					if err := tx.Model(&AgentSubUser{}).Where("agent_id IN ?", affectedAgentIDs).Pluck("user_id", &subIDs).Error; err != nil {
						return err
					}
					for _, uid := range subIDs {
						if _, ok := seenUsers[uid]; !ok {
							seenUsers[uid] = struct{}{}
							revokeUserIDs = append(revokeUserIDs, uid)
						}
					}
				}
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
				if before.EffectiveLevel() > 1 && before.ParentAgentID > 0 {
					parentChain, chainErr := GetAgentAncestorChain(tx, before.ParentAgentID)
					if chainErr != nil {
						return chainErr
					}
					parentFloor := ResolveEffectiveDefaultWholesaleRatio(parentChain)
					if r.LessThan(parentFloor) {
						return ErrAgentWholesaleBelowParent
					}
				}
				after.DefaultWholesaleRatio = FormatDecimalString(r)
				updates["default_wholesale_ratio"] = after.DefaultWholesaleRatio
			}
			if params.AllowedModels != nil {
				normModels := NormalizeStringList(*params.AllowedModels)
				if before.EffectiveLevel() > 1 && before.ParentAgentID > 0 {
					parentChain, chainErr := GetAgentAncestorChain(tx, before.ParentAgentID)
					if chainErr != nil {
						return chainErr
					}
					pModels, pRestricted, _, _ := ResolveEffectiveAgentWhitelist(parentChain)
					if !IsSubsetOfPolicy(pModels, pRestricted, normModels) {
						return ErrAgentWhitelistExceedsParent
					}
				}
				after.AllowedModels = normModels
				updates["allowed_models"] = after.AllowedModels
			}
			if params.AllowedGroups != nil {
				normGroups := NormalizeStringList(*params.AllowedGroups)
				if before.EffectiveLevel() > 1 && before.ParentAgentID > 0 {
					parentChain, chainErr := GetAgentAncestorChain(tx, before.ParentAgentID)
					if chainErr != nil {
						return chainErr
					}
					_, _, pGroups, pRestricted := ResolveEffectiveAgentWhitelist(parentChain)
					if !IsSubsetOfPolicy(pGroups, pRestricted, normGroups) {
						return ErrAgentWhitelistExceedsParent
					}
				}
				after.AllowedGroups = normGroups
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
				groupLayers := make([][]string, 0, AgentMaxLevel)
				if before.EffectiveLevel() > 1 && before.ParentAgentID > 0 {
					parentChain, chainErr := GetAgentAncestorChain(tx, before.ParentAgentID)
					if chainErr != nil {
						return chainErr
					}
					for _, a := range parentChain {
						if a != nil {
							groupLayers = append(groupLayers, a.AllowedGroups)
						}
					}
				}
				groupLayers = append(groupLayers, after.AllowedGroups)
				effGroups, groupsRestricted := IntersectAllowedPolicy(groupLayers...)
				if groupsRestricted && !slices.Contains(effGroups, after.DefaultSubUserGroup) {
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
			if params.AllowSelfOnlineTopUp != nil {
				disabled := boolInt(!*params.AllowSelfOnlineTopUp)
				after.DisableSelfOnlineTopUp = disabled
				updates["disable_self_online_topup"] = disabled
			}
			defaultedMaxSubAgents := false
			if govParent != nil {
				// P0-2: race-free parent governance enforcement under parent+child row locks.
				if govParent.AllowCreateSubAgent == 0 {
					if params.AllowCreateSubAgent != nil && *params.AllowCreateSubAgent != 0 {
						return ErrAgentSubAgentCreationDisabled
					}
					if params.MaxSubAgents != nil && *params.MaxSubAgents > before.MaxSubAgents {
						return ErrAgentSubAgentCreationDisabled
					}
				}
			}
			if params.AllowCreateSubAgent != nil {
				v := boolInt(*params.AllowCreateSubAgent != 0)
				if before.EffectiveLevel() >= AgentMaxLevel {
					if v != 0 {
						return ErrAgentMaxLevelExceeded
					}
					after.AllowCreateSubAgent = 0
					after.MaxSubAgents = 0
					updates["allow_create_sub_agent"] = 0
					updates["max_sub_agents"] = 0
				} else {
					after.AllowCreateSubAgent = v
					updates["allow_create_sub_agent"] = v
					if v != 0 && (params.MaxSubAgents == nil || *params.MaxSubAgents == 0) && after.MaxSubAgents <= 0 {
						defaultCap := DefaultMaxSubAgents
						if govParent != nil {
							parentCap := min(govParent.MaxSubAgents, MaxParentAssignedSubAgents)
							if parentCap < 1 {
								return ErrAgentMaxSubAgentsExceedsParent
							}
							defaultCap = min(DefaultMaxSubAgents, parentCap)
						}
						after.MaxSubAgents = defaultCap
						updates["max_sub_agents"] = defaultCap
						defaultedMaxSubAgents = true
					}
				}
			}
			if params.MaxSubAgents != nil {
				if *params.MaxSubAgents < 0 {
					return newAgentValidationError("Max sub-agents cannot be negative")
				}
				if before.EffectiveLevel() >= AgentMaxLevel {
					after.MaxSubAgents = 0
					updates["max_sub_agents"] = 0
				} else if !defaultedMaxSubAgents || *params.MaxSubAgents > 0 {
					after.MaxSubAgents = *params.MaxSubAgents
					updates["max_sub_agents"] = *params.MaxSubAgents
				}
			}
			if govParent != nil && before.EffectiveLevel() < AgentMaxLevel && (params.AllowCreateSubAgent != nil || params.MaxSubAgents != nil) {
				parentCap := min(govParent.MaxSubAgents, MaxParentAssignedSubAgents)
				if after.AllowCreateSubAgent != 0 {
					if after.MaxSubAgents < 1 || after.MaxSubAgents > parentCap {
						return ErrAgentMaxSubAgentsExceedsParent
					}
				} else if after.MaxSubAgents > parentCap && after.MaxSubAgents > before.MaxSubAgents {
					return ErrAgentMaxSubAgentsExceedsParent
				}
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
		if !errors.Is(err, errRetryAgentUniquenessLock) {
			break
		}
		if attempt == 2 {
			return nil, nil, nil, err
		}
	}
	if err != nil {
		return nil, nil, nil, err
	}
	// P2-5 + 3-level cascade: immediately revoke sessions of disabled agent,
	// all descendant agents, and all sub-users across the subtree (OWASP ASVS §3.3).
	for _, uid := range revokeUserIDs {
		_, _ = RevokeAllUserSessions(uid, "agent_disabled")
		_ = InvalidateUserTokensCache(uid)
	}
	notifyAgentsChanged(params.DefaultWholesaleRatio != nil)
	return &before, &after, revokeUserIDs, nil
}

func notifyAgentsChanged(pricingChanged bool) {
	BumpSyncTopic(SyncTopicAgents)
	if OnAgentsChanged != nil {
		OnAgentsChanged()
	}
	if pricingChanged {
		BumpSyncTopic(SyncTopicAgentPricing)
		if OnAgentPricingChanged != nil {
			OnAgentPricingChanged()
		}
	}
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
