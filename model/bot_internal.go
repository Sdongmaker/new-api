package model

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	BotAccountTypeAdmin       = "admin"
	BotAccountTypeLevel1Agent = "level1_agent"
	BotAccountTypeSubAgent    = "sub_agent"
	BotAccountTypeSubUser     = "sub_user"
	BotAccountTypeMainUser    = "main_user"
	BotAccountTypeUnknown     = "unknown"

	BotWalletActionGrant  = "grant"
	BotWalletActionDeduct = "deduct"
	BotWalletActionSet    = "set"

	BotCodeInvalidParameters   = "INVALID_PARAMETERS"
	BotCodeInsufficientBalance = "INSUFFICIENT_BALANCE"
	BotCodeAdminForbidden      = "ADMIN_FORBIDDEN"
	BotCodeSubAgentForbidden   = "SUB_AGENT_FORBIDDEN"
	BotCodeSubUserForbidden    = "SUB_USER_FORBIDDEN"
	BotCodeUserDisabled        = "USER_DISABLED"
	BotCodeAgentSuspended      = "AGENT_SUSPENDED"
	BotCodeAgentDisabled       = "AGENT_DISABLED"
	BotCodeInvalidUserRole     = "INVALID_USER_ROLE"
	BotCodeUserNotFound        = "USER_NOT_FOUND"
	BotCodeIdempotencyConflict = "IDEMPOTENCY_CONFLICT"
	BotCodeQuotaMismatch       = "QUOTA_MISMATCH"

	botLookupMaxMatches = 5
	botMaxRemarkRunes   = 200
)

var (
	botIdempotencyKeyRe = regexp.MustCompile(`^[A-Za-z0-9:._-]{8,128}$`)
	botSourceRe         = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,32}$`)
	botPositiveDigitsRe = regexp.MustCompile(`^[1-9][0-9]*$`)
)

// BotInternalError represents a structured HTTP error for the bot internal API.
type BotInternalError struct {
	HTTPStatus int
	Code       string
	Message    string
	Data       map[string]any
}

func (e *BotInternalError) Error() string {
	return e.Message
}

func newBotInternalError(status int, code, message string, data map[string]any) *BotInternalError {
	return &BotInternalError{
		HTTPStatus: status,
		Code:       code,
		Message:    message,
		Data:       data,
	}
}

// errBotOpCreateFailed wraps an INSERT failure inside DB.Transaction so the
// transaction always rolls back cleanly (preventing PostgreSQL SQLSTATE 25P02
// and double wallet updates) before re-checking idempotency outside the tx.
type errBotOpCreateFailed struct {
	cause error
}

func (e errBotOpCreateFailed) Error() string {
	return e.cause.Error()
}

func (e errBotOpCreateFailed) Unwrap() error {
	return e.cause
}

var errBotRetryWithAgentLock = errors.New("retry bot wallet adjust under agent lock order")

// BotInternalQuotaOp stores idempotent wallet adjustments executed via
// /api/internal/bot/*. Designed for SQLite, MySQL >= 5.7.8, and PostgreSQL >= 9.6.
type BotInternalQuotaOp struct {
	ID               int64  `json:"id" gorm:"primaryKey"`
	IdempotencyKey   string `json:"idempotency_key" gorm:"type:varchar(128);not null;uniqueIndex:uk_biq_idempotency_key"`
	UserID           int    `json:"user_id" gorm:"not null;index:idx_biq_user_created,priority:1"`
	AccountType      string `json:"account_type" gorm:"type:varchar(24);not null"`
	AgentID          int64  `json:"agent_id" gorm:"type:bigint;not null;default:0;index"`
	Action           string `json:"action" gorm:"type:varchar(16);not null"`
	RequestedQuota   int64  `json:"requested_quota" gorm:"type:bigint;not null"`
	HasExpectedQuota int    `json:"has_expected_quota" gorm:"type:int;not null;default:0"`
	ExpectedQuota    int64  `json:"expected_quota" gorm:"type:bigint;not null;default:0"`
	BeforeQuota      int64  `json:"before_quota" gorm:"type:bigint;not null"`
	AfterQuota       int64  `json:"after_quota" gorm:"type:bigint;not null"`
	DeltaQuota       int64  `json:"delta_quota" gorm:"type:bigint;not null"`
	AgentLedgerID    int64  `json:"agent_ledger_id" gorm:"type:bigint;not null;default:0"`
	AgentLedgerType  string `json:"agent_ledger_type" gorm:"type:varchar(32);not null;default:''"`
	Source           string `json:"source" gorm:"type:varchar(32);not null;default:'bot'"`
	Remark           string `json:"remark" gorm:"type:varchar(255);not null;default:''"`
	ClientIP         string `json:"client_ip" gorm:"type:varchar(64);not null;default:''"`
	RequestID        string `json:"request_id" gorm:"type:varchar(64);not null;default:'';index"`
	CreatedAt        int64  `json:"created_at" gorm:"type:bigint;not null;index:idx_biq_user_created,priority:2"`
}

func (BotInternalQuotaOp) TableName() string {
	return "bot_internal_quota_ops"
}

func migrateBotInternalTables() error {
	if DB == nil {
		return nil
	}
	return DB.AutoMigrate(&BotInternalQuotaOp{})
}

type BotInternalAgentInfo struct {
	AgentID         int64  `json:"agent_id"`
	Code            string `json:"code"`
	Name            string `json:"name"`
	Level           int    `json:"level"`
	Status          int    `json:"status"`
	SubdomainPrefix string `json:"subdomain_prefix"`
}

type BotInternalLookupUser struct {
	UserID                     int                   `json:"user_id"`
	Username                   string                `json:"username"`
	DisplayName                string                `json:"display_name"`
	Email                      string                `json:"email"`
	Status                     int                   `json:"status"`
	Quota                      int64                 `json:"quota"`
	UsedQuota                  int64                 `json:"used_quota"`
	Group                      string                `json:"group"`
	MatchBy                    string                `json:"match_by"`
	AccountType                string                `json:"account_type"`
	AllowBind                  bool                  `json:"allow_bind"`
	AllowEditBalance           bool                  `json:"allow_edit_balance"`
	RejectCode                 string                `json:"reject_code"`
	RejectReason               string                `json:"reject_reason"`
	HasPendingAgentApplication bool                  `json:"has_pending_agent_application"`
	AgentInfo                  *BotInternalAgentInfo `json:"agent_info,omitempty"`
}

type BotInternalLookupResult struct {
	Found        bool                     `json:"found"`
	ExactCount   int                      `json:"exact_count"`
	Ambiguous    bool                     `json:"ambiguous"`
	QuotaPerUnit int64                    `json:"quota_per_unit"`
	User         *BotInternalLookupUser   `json:"user"`
	Matches      []*BotInternalLookupUser `json:"matches"`
}

type botAccountClassification struct {
	AccountType      string
	AllowBind        bool
	AllowEditBalance bool
	RejectCode       string
	RejectReason     string
}

func classifyBotAccount(user *User, agent *Agent, isSubUser bool) botAccountClassification {
	if user == nil {
		return botAccountClassification{
			AccountType:  BotAccountTypeUnknown,
			RejectCode:   BotCodeUserNotFound,
			RejectReason: "用户不存在或已被删除",
		}
	}
	if user.Role >= common.RoleAdminUser {
		return botAccountClassification{
			AccountType:  BotAccountTypeAdmin,
			RejectCode:   BotCodeAdminForbidden,
			RejectReason: "管理员账号禁止通过外部接口绑定或操作余额",
		}
	}
	if agent != nil {
		if agent.EffectiveLevel() == 1 && agent.ParentAgentID == 0 {
			if user.Status != common.UserStatusEnabled || agent.Status == AgentStatusDisabled {
				return botAccountClassification{
					AccountType:  BotAccountTypeLevel1Agent,
					RejectCode:   BotCodeAgentDisabled,
					RejectReason: "该一级代理商已被禁用，无法绑定或编辑余额",
				}
			}
			if agent.Status == AgentStatusSuspended {
				return botAccountClassification{
					AccountType:  BotAccountTypeLevel1Agent,
					RejectCode:   BotCodeAgentSuspended,
					RejectReason: "该一级代理商已暂停，无法绑定或编辑余额",
				}
			}
			if agent.Status != AgentStatusActive {
				return botAccountClassification{
					AccountType:  BotAccountTypeLevel1Agent,
					RejectCode:   BotCodeAgentDisabled,
					RejectReason: "该一级代理商已被禁用，无法绑定或编辑余额",
				}
			}
			return botAccountClassification{
				AccountType:      BotAccountTypeLevel1Agent,
				AllowBind:        true,
				AllowEditBalance: true,
			}
		}
		return botAccountClassification{
			AccountType:  BotAccountTypeSubAgent,
			RejectCode:   BotCodeSubAgentForbidden,
			RejectReason: "二级/三级子代理商账号不支持外部直接操作，请联系上级代理商处理",
		}
	}
	if isSubUser {
		return botAccountClassification{
			AccountType:  BotAccountTypeSubUser,
			RejectCode:   BotCodeSubUserForbidden,
			RejectReason: "代理商子用户账号不支持外部直接操作，请联系所属代理商处理",
		}
	}
	if user.Role == common.RoleCommonUser {
		if user.Status != common.UserStatusEnabled {
			return botAccountClassification{
				AccountType:  BotAccountTypeMainUser,
				RejectCode:   BotCodeUserDisabled,
				RejectReason: "该主站账户已被禁用，无法绑定或编辑余额",
			}
		}
		return botAccountClassification{
			AccountType:      BotAccountTypeMainUser,
			AllowBind:        true,
			AllowEditBalance: true,
		}
	}
	return botAccountClassification{
		AccountType:  BotAccountTypeUnknown,
		RejectCode:   BotCodeInvalidUserRole,
		RejectReason: "该账号角色不支持外部操作",
	}
}

// LookupBotInternalUsers performs an exact (non-LIKE, non-paginated, non-deleted)
// lookup by id, username, email (case-insensitive), or auto precedence (id > username > email).
func LookupBotInternalUsers(keyword, matchBy string) (*BotInternalLookupResult, error) {
	kw := strings.TrimSpace(keyword)
	if kw == "" || utf8.RuneCountInString(kw) > 128 {
		return nil, newBotInternalError(http.StatusBadRequest, BotCodeInvalidParameters, "keyword 必填且长度须在 1 至 128 字符之间", nil)
	}
	mode := strings.ToLower(strings.TrimSpace(matchBy))
	if mode == "" {
		mode = "auto"
	}
	switch mode {
	case "auto", "id", "username", "email":
	default:
		return nil, newBotInternalError(http.StatusBadRequest, BotCodeInvalidParameters, "match_by 仅支持 auto、id、username 或 email", nil)
	}

	type matchedUser struct {
		user    User
		matchBy string
	}
	var candidates []matchedUser
	seen := make(map[int]struct{}, botLookupMaxMatches+1)
	extraExactCount := 0

	appendUser := func(u User, by string) {
		if _, exists := seen[u.Id]; exists {
			return
		}
		seen[u.Id] = struct{}{}
		candidates = append(candidates, matchedUser{user: u, matchBy: by})
	}

	if mode == "id" {
		id, ok := parseBotPositiveInt(kw)
		if !ok {
			return nil, newBotInternalError(http.StatusBadRequest, BotCodeInvalidParameters, "match_by=id 时 keyword 必须为正整数", nil)
		}
		var u User
		if err := DB.Where("id = ?", id).First(&u).Error; err == nil {
			appendUser(u, "id")
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
	} else {
		if mode == "auto" {
			if id, ok := parseBotPositiveInt(kw); ok {
				var u User
				if err := DB.Where("id = ?", id).First(&u).Error; err == nil {
					appendUser(u, "id")
				} else if !errors.Is(err, gorm.ErrRecordNotFound) {
					return nil, err
				}
			}
		}
		if mode == "auto" || mode == "username" {
			var u User
			if err := DB.Where("username = ?", kw).First(&u).Error; err == nil {
				appendUser(u, "username")
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, err
			}
		}
		if mode == "auto" || mode == "email" {
			var emailUsers []User
			if err := DB.Where("email <> '' AND LOWER(email) = LOWER(?)", kw).
				Order("id asc").
				Limit(botLookupMaxMatches + 1).
				Find(&emailUsers).Error; err != nil {
				return nil, err
			}
			for _, u := range emailUsers {
				appendUser(u, "email")
			}
			if len(emailUsers) > botLookupMaxMatches {
				var totalEmailMatches int64
				if err := DB.Model(&User{}).Where("email <> '' AND LOWER(email) = LOWER(?)", kw).Count(&totalEmailMatches).Error; err != nil {
					return nil, err
				}
				if int(totalEmailMatches) > len(emailUsers) {
					extraExactCount = int(totalEmailMatches) - len(emailUsers)
				}
			}
		}
	}

	exactCount := len(candidates) + extraExactCount
	if exactCount == 0 {
		return &BotInternalLookupResult{
			Found:        false,
			ExactCount:   0,
			Ambiguous:    false,
			QuotaPerUnit: int64(common.QuotaPerUnit),
			User:         nil,
			Matches:      []*BotInternalLookupUser{},
		}, nil
	}

	displayCandidates := candidates
	if len(displayCandidates) > botLookupMaxMatches {
		displayCandidates = displayCandidates[:botLookupMaxMatches]
	}

	userIDs := make([]int, 0, len(displayCandidates))
	for _, c := range displayCandidates {
		userIDs = append(userIDs, c.user.Id)
	}

	agentByUser := make(map[int]*Agent, len(userIDs))
	var agents []Agent
	if err := DB.Where("user_id IN ?", userIDs).Find(&agents).Error; err != nil {
		return nil, err
	}
	for i := range agents {
		agentByUser[agents[i].UserID] = &agents[i]
	}

	subUserSet := make(map[int]struct{}, len(userIDs))
	var subUserIDs []int
	if err := DB.Model(&AgentSubUser{}).Where("user_id IN ?", userIDs).Pluck("user_id", &subUserIDs).Error; err != nil {
		return nil, err
	}
	for _, uid := range subUserIDs {
		subUserSet[uid] = struct{}{}
	}

	pendingAppSet := make(map[int]struct{}, len(userIDs))
	var pendingAppUserIDs []int
	if err := DB.Model(&AgentApplication{}).
		Where("user_id IN ? AND status = ?", userIDs, AgentApplicationStatusPending).
		Pluck("user_id", &pendingAppUserIDs).Error; err != nil {
		return nil, err
	}
	for _, uid := range pendingAppUserIDs {
		pendingAppSet[uid] = struct{}{}
	}

	matches := make([]*BotInternalLookupUser, 0, len(displayCandidates))
	for _, item := range displayCandidates {
		u := item.user
		agent := agentByUser[u.Id]
		_, isSub := subUserSet[u.Id]
		_, hasPendingApp := pendingAppSet[u.Id]
		cls := classifyBotAccount(&u, agent, isSub)

		entry := &BotInternalLookupUser{
			UserID:                     u.Id,
			Username:                   u.Username,
			DisplayName:                u.DisplayName,
			Email:                      u.Email,
			Status:                     u.Status,
			Quota:                      int64(u.Quota),
			UsedQuota:                  int64(u.UsedQuota),
			Group:                      u.Group,
			MatchBy:                    item.matchBy,
			AccountType:                cls.AccountType,
			AllowBind:                  cls.AllowBind,
			AllowEditBalance:           cls.AllowEditBalance,
			RejectCode:                 cls.RejectCode,
			RejectReason:               cls.RejectReason,
			HasPendingAgentApplication: hasPendingApp,
		}
		if agent != nil {
			entry.AgentInfo = &BotInternalAgentInfo{
				AgentID:         agent.ID,
				Code:            agent.Code,
				Name:            agent.Name,
				Level:           agent.EffectiveLevel(),
				Status:          agent.Status,
				SubdomainPrefix: agent.SubdomainPrefix,
			}
		}
		matches = append(matches, entry)
	}

	res := &BotInternalLookupResult{
		Found:        true,
		ExactCount:   exactCount,
		Ambiguous:    exactCount > 1,
		QuotaPerUnit: int64(common.QuotaPerUnit),
		Matches:      matches,
	}
	if exactCount == 1 {
		res.User = matches[0]
	}
	return res, nil
}

type BotInternalAdjustParams struct {
	UserID         int
	Action         string
	Quota          int64
	ExpectedQuota  *int64
	IdempotencyKey string
	Remark         string
	Source         string
	ClientIP       string
	RequestID      string
}

type BotInternalAdjustResult struct {
	OperationID      int64  `json:"operation_id"`
	IdempotencyKey   string `json:"idempotency_key"`
	IdempotentReplay bool   `json:"idempotent_replay"`
	UserID           int    `json:"user_id"`
	Username         string `json:"username"`
	AccountType      string `json:"account_type"`
	AgentID          int64  `json:"agent_id"`
	Action           string `json:"action"`
	RequestedQuota   int64  `json:"requested_quota"`
	BeforeQuota      int64  `json:"before_quota"`
	AfterQuota       int64  `json:"after_quota"`
	DeltaQuota       int64  `json:"delta_quota"`
	QuotaPerUnit     int64  `json:"quota_per_unit"`
	AgentLedgerID    int64  `json:"agent_ledger_id"`
	AgentLedgerType  string `json:"agent_ledger_type"`
	CreatedAt        int64  `json:"created_at"`

	Source string `json:"-"`
	Remark string `json:"-"`
}

// AdjustBotInternalWalletTx atomically adjusts a main_user or active level1_agent
// wallet balance (grant / deduct / set) with strict idempotency, optional CAS
// expected_quota guard, agents->users lock ordering, L1 agent_ledger conservation,
// PostgreSQL 25P02-safe conflict rollback, and post-commit Redis delta sync.
func AdjustBotInternalWalletTx(params BotInternalAdjustParams) (*BotInternalAdjustResult, error) {
	if params.UserID <= 0 {
		return nil, newBotInternalError(http.StatusBadRequest, BotCodeInvalidParameters, "user_id 必须为正整数", nil)
	}
	action := strings.ToLower(strings.TrimSpace(params.Action))
	switch action {
	case BotWalletActionGrant, BotWalletActionDeduct:
		if params.Quota < 1 || params.Quota > int64(common.MaxWalletQuota) {
			return nil, newBotInternalError(http.StatusBadRequest, BotCodeInvalidParameters, "quota 必须为正整数且不超过系统钱包额度上限", nil)
		}
	case BotWalletActionSet:
		if params.Quota < 0 || params.Quota > int64(common.MaxWalletQuota) {
			return nil, newBotInternalError(http.StatusBadRequest, BotCodeInvalidParameters, "quota 必须为非负整数且不超过系统钱包额度上限", nil)
		}
	default:
		return nil, newBotInternalError(http.StatusBadRequest, BotCodeInvalidParameters, "action 仅支持 grant、deduct 或 set", nil)
	}

	hasExpected := 0
	var expectedVal int64
	if params.ExpectedQuota != nil {
		if *params.ExpectedQuota < 0 || *params.ExpectedQuota > int64(common.MaxWalletQuota) {
			return nil, newBotInternalError(http.StatusBadRequest, BotCodeInvalidParameters, "expected_quota 必须为非负整数且不超过系统钱包额度上限", nil)
		}
		hasExpected = 1
		expectedVal = *params.ExpectedQuota
	}

	idemKey := strings.TrimSpace(params.IdempotencyKey)
	if !botIdempotencyKeyRe.MatchString(idemKey) {
		return nil, newBotInternalError(http.StatusBadRequest, BotCodeInvalidParameters, "idempotency_key 格式不合法，须为 8 至 128 位字母、数字或 :._-", nil)
	}

	source := strings.TrimSpace(params.Source)
	if source == "" {
		source = "bot"
	}
	if !botSourceRe.MatchString(source) {
		return nil, newBotInternalError(http.StatusBadRequest, BotCodeInvalidParameters, "source 格式不合法，须为 1 至 32 位字母、数字、_ 或 -", nil)
	}

	remark := sanitizeBotRemark(params.Remark)
	if utf8.RuneCountInString(remark) > botMaxRemarkRunes {
		return nil, newBotInternalError(http.StatusBadRequest, BotCodeInvalidParameters, "remark 长度不能超过 200 个字符", nil)
	}

	clientIP := strings.TrimSpace(params.ClientIP)
	if len(clientIP) > 64 {
		clientIP = clientIP[:64]
	}
	requestID := strings.TrimSpace(params.RequestID)
	if len(requestID) > 64 {
		requestID = requestID[:64]
	}

	var result *BotInternalAdjustResult
	now := common.GetTimestamp()

	// Lightweight non-locking pre-check outside DB.Transaction avoids acquiring
	// a MySQL InnoDB gap lock on missing uk_agents_user_id rows for main_user
	// (preventing AB-BA Error 1213 deadlocks with concurrent ApproveAgentApplicationTx
	// / CreateAgentTx) while preserving strict agents -> users lock order for agents.
	var precheckAgentCount int64
	if err := DB.Model(&Agent{}).Where("user_id = ?", params.UserID).Count(&precheckAgentCount).Error; err != nil {
		return nil, err
	}
	lockAgentFirst := precheckAgentCount > 0

	const maxAttempts = 3
	for attempt := range maxAttempts {
		err := DB.Transaction(func(tx *gorm.DB) error {
			var agent Agent
			var agentPtr *Agent
			if lockAgentFirst {
				// Agent lock order: 1. agents (FOR UPDATE) -> 2. users (FOR UPDATE)
				if err := lockForUpdate(tx).Where("user_id = ?", params.UserID).First(&agent).Error; err == nil {
					agentPtr = &agent
				} else if !errors.Is(err, gorm.ErrRecordNotFound) {
					return err
				}
			}

			// Lock user with Unscoped() so idempotent replays for a later-soft-deleted
			// user still return the original committed outcome consistently.
			var user User
			userFound := true
			if err := lockForUpdate(tx).Unscoped().Where("id = ?", params.UserID).First(&user).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					userFound = false
				} else {
					return err
				}
			}

			// Linearization guard for main_user fast path: this first non-locking SELECT
			// inside tx establishes a MySQL REPEATABLE READ snapshot AFTER holding the
			// users row lock, so any concurrently committed agent upgrade is visible.
			// Never proceed with an unlocked agent row — roll back and retry under
			// strict agents -> users lock order.
			if agentPtr == nil && userFound {
				var concurrentAgent Agent
				if err := tx.Where("user_id = ?", params.UserID).First(&concurrentAgent).Error; err == nil {
					return errBotRetryWithAgentLock
				} else if !errors.Is(err, gorm.ErrRecordNotFound) {
					return err
				}
			}

			// Check idempotency under row lock BEFORE soft-delete / mutable status checks
			// so a replay always returns the original committed outcome.
			var existing BotInternalQuotaOp
			if err := tx.Where("idempotency_key = ?", idemKey).First(&existing).Error; err == nil {
				if botQuotaOpMatches(&existing, params.UserID, action, params.Quota, hasExpected, expectedVal) {
					result = buildBotAdjustResult(&existing, user.Username, true)
					return nil
				}
				return newBotInternalError(http.StatusConflict, BotCodeIdempotencyConflict, "幂等键已用于其他请求参数", nil)
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}

			if !userFound || user.DeletedAt.Valid {
				return newBotInternalError(http.StatusNotFound, BotCodeUserNotFound, "用户不存在或已被删除", nil)
			}

			var subCount int64
			if err := tx.Model(&AgentSubUser{}).Where("user_id = ?", params.UserID).Count(&subCount).Error; err != nil {
				return err
			}

			cls := classifyBotAccount(&user, agentPtr, subCount > 0)
			if !cls.AllowEditBalance {
				return newBotInternalError(http.StatusForbidden, cls.RejectCode, cls.RejectReason, nil)
			}

			before := int64(user.Quota)
			if hasExpected == 1 && before != expectedVal {
				return newBotInternalError(http.StatusConflict, BotCodeQuotaMismatch, "账户余额已发生变化，请重新查询后重试", map[string]any{
					"current_quota": before,
				})
			}

			var after, delta int64
			switch action {
			case BotWalletActionGrant:
				if before > int64(common.MaxWalletQuota)-params.Quota {
					return newBotInternalError(http.StatusBadRequest, BotCodeInvalidParameters, "调整后余额超过系统最大钱包额度上限", nil)
				}
				delta = params.Quota
				after = before + params.Quota
				res := tx.Model(&User{}).
					Where("id = ? AND quota <= ?", user.Id, int64(common.MaxWalletQuota)-params.Quota).
					Update("quota", gorm.Expr("quota + ?", params.Quota))
				if res.Error != nil {
					return res.Error
				}
				if res.RowsAffected != 1 {
					return newBotInternalError(http.StatusBadRequest, BotCodeInvalidParameters, "调整后余额超过系统最大钱包额度上限", nil)
				}
			case BotWalletActionDeduct:
				if before < params.Quota {
					return newBotInternalError(http.StatusBadRequest, BotCodeInsufficientBalance, "账户余额不足，无法扣减", nil)
				}
				delta = -params.Quota
				after = before - params.Quota
				res := tx.Model(&User{}).
					Where("id = ? AND quota >= ?", user.Id, params.Quota).
					Update("quota", gorm.Expr("quota - ?", params.Quota))
				if res.Error != nil {
					return res.Error
				}
				if res.RowsAffected != 1 {
					return newBotInternalError(http.StatusBadRequest, BotCodeInsufficientBalance, "账户余额不足，无法扣减", nil)
				}
			case BotWalletActionSet:
				after = params.Quota
				delta = after - before
				if delta != 0 {
					res := tx.Model(&User{}).
						Where("id = ? AND quota = ?", user.Id, before).
						Update("quota", after)
					if res.Error != nil {
						return res.Error
					}
					if res.RowsAffected != 1 {
						var latest User
						currentQuota := before
						if err := tx.Select("quota").Where("id = ?", user.Id).First(&latest).Error; err == nil {
							currentQuota = int64(latest.Quota)
						}
						return newBotInternalError(http.StatusConflict, BotCodeQuotaMismatch, "账户余额已发生变化，请重新查询后重试", map[string]any{
							"current_quota": currentQuota,
						})
					}
				}
			}

			var agentID int64
			var ledgerID int64
			var ledgerType string
			if cls.AccountType == BotAccountTypeLevel1Agent && agentPtr != nil {
				agentID = agentPtr.ID
				if delta != 0 {
					var ledgerAmount int64
					if delta > 0 {
						ledgerType = AgentLedgerTypePlatformFund
						ledgerAmount = delta
					} else {
						ledgerType = AgentLedgerTypePlatformDeduct
						ledgerAmount = -delta
					}
					ledgerRemark := remark
					if ledgerRemark == "" {
						ledgerRemark = fmt.Sprintf("bot:%s %s", source, action)
					}
					ledger := AgentLedger{
						IdempotencyKey:   botAgentLedgerIdemKey(idemKey),
						AgentID:          agentPtr.ID,
						SubUserID:        0,
						Type:             ledgerType,
						Amount:           ledgerAmount,
						AgentQuotaBefore: before,
						AgentQuotaAfter:  after,
						SubQuotaBefore:   0,
						SubQuotaAfter:    0,
						OperatorUserID:   0,
						OperatorRole:     "system",
						RefID:            fmt.Sprintf("bot:%s", source),
						Remark:           ledgerRemark,
						CreatedAt:        now,
					}
					if err := tx.Create(&ledger).Error; err != nil {
						return errBotOpCreateFailed{cause: err}
					}
					ledgerID = ledger.ID
				}
			}

			op := BotInternalQuotaOp{
				IdempotencyKey:   idemKey,
				UserID:           user.Id,
				AccountType:      cls.AccountType,
				AgentID:          agentID,
				Action:           action,
				RequestedQuota:   params.Quota,
				HasExpectedQuota: hasExpected,
				ExpectedQuota:    expectedVal,
				BeforeQuota:      before,
				AfterQuota:       after,
				DeltaQuota:       delta,
				AgentLedgerID:    ledgerID,
				AgentLedgerType:  ledgerType,
				Source:           source,
				Remark:           remark,
				ClientIP:         clientIP,
				RequestID:        requestID,
				CreatedAt:        now,
			}
			if err := tx.Create(&op).Error; err != nil {
				return errBotOpCreateFailed{cause: err}
			}
			result = buildBotAdjustResult(&op, user.Username, false)
			return nil
		})
		if errors.Is(err, errBotRetryWithAgentLock) {
			lockAgentFirst = true
			if attempt == maxAttempts-1 {
				return nil, newBotInternalError(http.StatusConflict, BotCodeQuotaMismatch, "账户状态正在变更，请稍后重试", nil)
			}
			continue
		}
		if err != nil {
			var createErr errBotOpCreateFailed
			if errors.As(err, &createErr) {
				// Transaction rolled back cleanly (PG 25P02-safe); re-read outside tx.
				var existing BotInternalQuotaOp
				if lookupErr := DB.Where("idempotency_key = ?", idemKey).First(&existing).Error; lookupErr == nil {
					if botQuotaOpMatches(&existing, params.UserID, action, params.Quota, hasExpected, expectedVal) {
						username := ""
						var u User
						if uErr := DB.Unscoped().Select("username").Where("id = ?", existing.UserID).First(&u).Error; uErr == nil {
							username = u.Username
						}
						return buildBotAdjustResult(&existing, username, true), nil
					}
					return nil, newBotInternalError(http.StatusConflict, BotCodeIdempotencyConflict, "幂等键已用于其他请求参数", nil)
				}
				return nil, createErr.cause
			}
			return nil, err
		}
		break
	}

	if result != nil && !result.IdempotentReplay && result.DeltaQuota != 0 {
		syncBotWalletQuotaCacheDelta(result.UserID, result.DeltaQuota)
	}
	return result, nil
}

func botQuotaOpMatches(op *BotInternalQuotaOp, userID int, action string, requestedQuota int64, hasExpected int, expectedQuota int64) bool {
	if op == nil {
		return false
	}
	return op.UserID == userID &&
		op.Action == action &&
		op.RequestedQuota == requestedQuota &&
		op.HasExpectedQuota == hasExpected &&
		op.ExpectedQuota == expectedQuota
}

func buildBotAdjustResult(op *BotInternalQuotaOp, username string, replayed bool) *BotInternalAdjustResult {
	return &BotInternalAdjustResult{
		OperationID:      op.ID,
		IdempotencyKey:   op.IdempotencyKey,
		IdempotentReplay: replayed,
		UserID:           op.UserID,
		Username:         username,
		AccountType:      op.AccountType,
		AgentID:          op.AgentID,
		Action:           op.Action,
		RequestedQuota:   op.RequestedQuota,
		BeforeQuota:      op.BeforeQuota,
		AfterQuota:       op.AfterQuota,
		DeltaQuota:       op.DeltaQuota,
		QuotaPerUnit:     int64(common.QuotaPerUnit),
		AgentLedgerID:    op.AgentLedgerID,
		AgentLedgerType:  op.AgentLedgerType,
		CreatedAt:        op.CreatedAt,
		Source:           op.Source,
		Remark:           op.Remark,
	}
}

func botAgentLedgerIdemKey(idemKey string) string {
	sum := sha256.Sum256([]byte(idemKey))
	return fmt.Sprintf("bot:sha256:%x", sum)
}

func syncBotWalletQuotaCacheDelta(userID int, delta int64) {
	if userID <= 0 || delta == 0 {
		return
	}
	if common.RedisEnabled {
		if err := cacheIncrUserQuota(userID, delta); err != nil {
			common.SysError(common.LogText("failed to sync bot wallet quota delta for user %d: %s", userID, err.Error()))
		}
	}
	if delta > 0 {
		rearmWalletQuotaReminderIfRecovered(userID)
	}
}

func sanitizeBotRemark(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func parseBotPositiveInt(s string) (int, bool) {
	if !botPositiveDigitsRe.MatchString(s) {
		return 0, false
	}
	v, err := strconv.Atoi(s)
	if err != nil || v <= 0 {
		return 0, false
	}
	return v, true
}
