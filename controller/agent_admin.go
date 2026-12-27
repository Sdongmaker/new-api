package controller

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

type adminCreateAgentRequest struct {
	UserID                  int      `json:"user_id"`
	Username                string   `json:"username"`
	Password                string   `json:"password"`
	Email                   string   `json:"email"`
	Name                    string   `json:"name"`
	SubdomainPrefix         string   `json:"subdomain_prefix"`
	BrandName               string   `json:"brand_name"`
	LogoURL                 string   `json:"logo_url"`
	FooterHTML              string   `json:"footer_html"`
	ContactInfo             string   `json:"contact_info"`
	DefaultWholesaleRatio   string   `json:"default_wholesale_ratio"`
	AllowedModels           []string `json:"allowed_models"`
	AllowedGroups           []string `json:"allowed_groups"`
	DefaultSubUserGroup     string   `json:"default_sub_user_group"`
	AllowSelfRegister       *int     `json:"allow_self_register"`
	AllowSubOnlineTopUp     *bool    `json:"allow_sub_online_topup"`
	EnforceAPIHostIsolation *int     `json:"enforce_api_host_isolation"`
	RegisterWelcomeQuota    int64    `json:"register_welcome_quota"`
	MaxSubUsers             int      `json:"max_sub_users"`
	Remark                  string   `json:"remark"`
}

type adminUpdateAgentRequest struct {
	Name                    *string   `json:"name"`
	Status                  *int      `json:"status"`
	SubdomainPrefix         *string   `json:"subdomain_prefix"`
	BrandName               *string   `json:"brand_name"`
	LogoURL                 *string   `json:"logo_url"`
	FooterHTML              *string   `json:"footer_html"`
	ContactInfo             *string   `json:"contact_info"`
	DefaultWholesaleRatio   *string   `json:"default_wholesale_ratio"`
	AllowedModels           *[]string `json:"allowed_models"`
	AllowedGroups           *[]string `json:"allowed_groups"`
	DefaultSubUserGroup     *string   `json:"default_sub_user_group"`
	DefaultTemplateID       *int64    `json:"default_template_id"`
	AllowSelfRegister       *int      `json:"allow_self_register"`
	AllowSubOnlineTopUp     *bool     `json:"allow_sub_online_topup"`
	EnforceAPIHostIsolation *int      `json:"enforce_api_host_isolation"`
	RegisterWelcomeQuota    *int64    `json:"register_welcome_quota"`
	MaxSubUsers             *int      `json:"max_sub_users"`
	Remark                  *string   `json:"remark"`
	ResetPortalConfig       *bool     `json:"reset_portal_config"`
}

type adminFundAgentRequest struct {
	Action         string `json:"action"`
	Amount         int64  `json:"amount"`
	IdempotencyKey string `json:"idempotency_key"`
	Remark         string `json:"remark"`
}

type adminAgentSummary struct {
	*model.Agent
	AllowSubOnlineTopUp bool   `json:"allow_sub_online_topup"`
	Username            string `json:"username"`
	WalletQuota         int64  `json:"wallet_quota"`
	SubUserCount        int64  `json:"sub_user_count"`
	PendingProfitQuota  int64  `json:"pending_profit_quota"`
	SettledProfitQuota  int64  `json:"settled_profit_quota"`
	SubdomainURL        string `json:"subdomain_url"`
}

type agentAuditSnapshot struct {
	*model.Agent
	AllowSubOnlineTopUp bool `json:"allow_sub_online_topup"`
}

func buildAgentAuditSnapshot(agent *model.Agent) *agentAuditSnapshot {
	if agent == nil {
		return nil
	}
	return &agentAuditSnapshot{
		Agent:               agent,
		AllowSubOnlineTopUp: agent.AllowsSubOnlineTopUp(),
	}
}

func buildAdminAgentSummary(agent *model.Agent) adminAgentSummary {
	summary := adminAgentSummary{
		Agent:               agent,
		AllowSubOnlineTopUp: agent.AllowsSubOnlineTopUp(),
		SubdomainURL:        "https://" + agent.SubdomainPrefix + "." + agent_setting.RootDomain(),
	}
	if user, err := model.GetUserById(agent.UserID, false); err == nil && user != nil {
		summary.Username = user.Username
		summary.WalletQuota = int64(user.Quota)
	}
	if cnt, err := model.CountAgentSubUsers(agent.ID); err == nil {
		summary.SubUserCount = cnt
	}
	var pendingSum, settledSum int64
	_ = model.DB.Model(&model.AgentProfitRecord{}).
		Where("agent_id = ? AND status = ?", agent.ID, model.AgentProfitStatusPending).
		Select("COALESCE(SUM(profit_quota), 0)").Scan(&pendingSum).Error
	_ = model.DB.Model(&model.AgentProfitRecord{}).
		Where("agent_id = ? AND status = ?", agent.ID, model.AgentProfitStatusSettled).
		Select("COALESCE(SUM(profit_quota), 0)").Scan(&settledSum).Error
	summary.PendingProfitQuota = pendingSum
	summary.SettledProfitQuota = settledSum
	return summary
}

func AdminListAgents(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	status, _ := strconv.Atoi(c.Query("status"))
	agents, total, err := model.ListAgents(model.AgentListFilter{
		Status:  status,
		Keyword: c.Query("keyword"),
	}, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// P2-3: batch aggregate stats instead of per-agent N+1 queries.
	stats := model.BatchGetAgentStats(agents)
	items := make([]adminAgentSummary, 0, len(agents))
	for _, a := range agents {
		st := stats[a.ID]
		items = append(items, adminAgentSummary{
			Agent:               a,
			AllowSubOnlineTopUp: a.AllowsSubOnlineTopUp(),
			Username:            st.Username,
			WalletQuota:         st.WalletQuota,
			SubUserCount:        st.SubUserCount,
			PendingProfitQuota:  st.PendingProfitQuota,
			SettledProfitQuota:  st.SettledProfitQuota,
			SubdomainURL:        "https://" + a.SubdomainPrefix + "." + agent_setting.RootDomain(),
		})
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(items)
	common.ApiSuccess(c, pageInfo)
}

func AdminGetAgent(c *gin.Context) {
	agentID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || agentID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	agent, err := model.GetAgentByID(agentID)
	if err != nil {
		writeAgentModelError(c, err)
		return
	}
	common.ApiSuccess(c, buildAdminAgentSummary(agent))
}

func AdminCreateAgent(c *gin.Context) {
	var req adminCreateAgentRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	cleanLogo, err := service.ValidateAgentHTTPSURL(req.LogoURL, "Logo URL must be a valid HTTPS URL")
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}
	req.LogoURL = cleanLogo
	// P0-8: sanitize footer_html and validate brand_name / contact_info lengths & control chars.
	sanitizedFooter, err := service.SanitizeAgentFooterHTML(req.FooterHTML)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}
	cleanBrand, err := service.ValidateAgentBrandName(req.BrandName)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}
	cleanContact, err := service.ValidateAgentContactInfo(req.ContactInfo)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}
	req.FooterHTML = sanitizedFooter
	req.BrandName = cleanBrand
	req.ContactInfo = cleanContact
	ratio := decimal.NewFromInt(1)
	ratioExplicit := false
	minRatio := decimal.RequireFromString("0.000001")
	maxRatio := decimal.NewFromInt(100)
	if s := strings.TrimSpace(req.DefaultWholesaleRatio); s != "" {
		parsed, err := decimal.NewFromString(s)
		if err != nil {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid wholesale ratio"))
			return
		}
		if parsed.LessThan(minRatio) || parsed.GreaterThan(maxRatio) {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Wholesale ratio must be between 0.000001 and 100"))
			return
		}
		ratio = parsed
		ratioExplicit = true
	}
	allowSelfReg := 1
	if req.AllowSelfRegister != nil {
		allowSelfReg = *req.AllowSelfRegister
	}
	enforceIsolation := 0
	if req.EnforceAPIHostIsolation != nil {
		enforceIsolation = *req.EnforceAPIHostIsolation
	}
	actorRole := roleNameForAudit(c.GetInt("role"))
	agent, user, err := model.CreateAgentTx(model.CreateAgentParams{
		UserID:                        req.UserID,
		Username:                      req.Username,
		Password:                      req.Password,
		Email:                         req.Email,
		Name:                          req.Name,
		SubdomainPrefix:               req.SubdomainPrefix,
		BrandName:                     req.BrandName,
		LogoURL:                       req.LogoURL,
		FooterHTML:                    req.FooterHTML,
		ContactInfo:                   req.ContactInfo,
		DefaultWholesaleRatio:         ratio,
		DefaultWholesaleRatioExplicit: ratioExplicit,
		AllowedModels:                 req.AllowedModels,
		AllowedGroups:                 req.AllowedGroups,
		DefaultSubUserGroup:           req.DefaultSubUserGroup,
		AllowSelfRegister:             allowSelfReg,
		AllowSubOnlineTopUp:           req.AllowSubOnlineTopUp,
		EnforceAPIHostIsolation:       enforceIsolation,
		RegisterWelcomeQuota:          req.RegisterWelcomeQuota,
		MaxSubUsers:                   req.MaxSubUsers,
		Remark:                        req.Remark,
		OperatorUserID:                c.GetInt("id"),
		OperatorRole:                  actorRole,
	})
	if err != nil {
		writeAgentModelError(c, err)
		return
	}
	_ = service.InvalidateAgentDomainCache(c.Request.Context())
	model.RecordAgentAuditLog(c, model.RecordAgentAuditParams{
		AgentID:       agent.ID,
		ActorUserID:   c.GetInt("id"),
		ActorUsername: c.GetString("username"),
		ActorRole:     actorRole,
		Action:        "agent.create",
		TargetType:    "agent",
		TargetID:      strconv.FormatInt(agent.ID, 10),
		After:         buildAgentAuditSnapshot(agent),
	})
	summary := buildAdminAgentSummary(agent)
	if user != nil {
		summary.Username = user.Username
		summary.WalletQuota = int64(user.Quota)
	}
	common.ApiSuccess(c, summary)
}

func AdminUpdateAgent(c *gin.Context) {
	agentID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || agentID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var req adminUpdateAgentRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if req.LogoURL != nil {
		cleanLogo, err := service.ValidateAgentHTTPSURL(*req.LogoURL, "Logo URL must be a valid HTTPS URL")
		if err != nil {
			common.ApiErrorStatus(c, http.StatusBadRequest, err)
			return
		}
		req.LogoURL = &cleanLogo
	}
	if req.FooterHTML != nil {
		sanitizedFooter, err := service.SanitizeAgentFooterHTML(*req.FooterHTML)
		if err != nil {
			common.ApiErrorStatus(c, http.StatusBadRequest, err)
			return
		}
		req.FooterHTML = &sanitizedFooter
	}
	if req.BrandName != nil {
		cleanBrand, err := service.ValidateAgentBrandName(*req.BrandName)
		if err != nil {
			common.ApiErrorStatus(c, http.StatusBadRequest, err)
			return
		}
		req.BrandName = &cleanBrand
	}
	if req.ContactInfo != nil {
		cleanContact, err := service.ValidateAgentContactInfo(*req.ContactInfo)
		if err != nil {
			common.ApiErrorStatus(c, http.StatusBadRequest, err)
			return
		}
		req.ContactInfo = &cleanContact
	}
	var ratioPtr *decimal.Decimal
	if req.DefaultWholesaleRatio != nil {
		parsed, err := decimal.NewFromString(strings.TrimSpace(*req.DefaultWholesaleRatio))
		if err != nil {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid wholesale ratio"))
			return
		}
		minRatio := decimal.RequireFromString("0.000001")
		maxRatio := decimal.NewFromInt(100)
		if parsed.LessThan(minRatio) || parsed.GreaterThan(maxRatio) {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Wholesale ratio must be between 0.000001 and 100"))
			return
		}
		ratioPtr = &parsed
	}
	var portalConfigPtr *model.AgentPortalConfig
	if req.ResetPortalConfig != nil && *req.ResetPortalConfig {
		def := model.DefaultAgentPortalConfig()
		portalConfigPtr = &def
	}
	before, after, err := model.UpdateAgentTx(agentID, model.UpdateAgentParams{
		Name:                    req.Name,
		Status:                  req.Status,
		SubdomainPrefix:         req.SubdomainPrefix,
		BrandName:               req.BrandName,
		LogoURL:                 req.LogoURL,
		FooterHTML:              req.FooterHTML,
		ContactInfo:             req.ContactInfo,
		PortalConfig:            portalConfigPtr,
		DefaultWholesaleRatio:   ratioPtr,
		AllowedModels:           req.AllowedModels,
		AllowedGroups:           req.AllowedGroups,
		DefaultSubUserGroup:     req.DefaultSubUserGroup,
		DefaultTemplateID:       req.DefaultTemplateID,
		AllowSelfRegister:       req.AllowSelfRegister,
		AllowSubOnlineTopUp:     req.AllowSubOnlineTopUp,
		EnforceAPIHostIsolation: req.EnforceAPIHostIsolation,
		RegisterWelcomeQuota:    req.RegisterWelcomeQuota,
		MaxSubUsers:             req.MaxSubUsers,
		Remark:                  req.Remark,
	})
	if err != nil {
		writeAgentModelError(c, err)
		return
	}
	_ = service.InvalidateAgentDomainCache(c.Request.Context())
	model.RecordAgentAuditLog(c, model.RecordAgentAuditParams{
		AgentID:       agentID,
		ActorUserID:   c.GetInt("id"),
		ActorUsername: c.GetString("username"),
		ActorRole:     roleNameForAudit(c.GetInt("role")),
		Action:        "agent.update",
		TargetType:    "agent",
		TargetID:      strconv.FormatInt(agentID, 10),
		Before:        buildAgentAuditSnapshot(before),
		After:         buildAgentAuditSnapshot(after),
	})
	common.ApiSuccess(c, buildAdminAgentSummary(after))
}

func AdminFundAgent(c *gin.Context) {
	agentID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || agentID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var req adminFundAgentRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	actorRole := roleNameForAudit(c.GetInt("role"))
	ledger, replayed, err := model.PlatformFundAgentTx(
		agentID,
		strings.TrimSpace(req.Action),
		req.Amount,
		req.IdempotencyKey,
		c.GetInt("id"),
		actorRole,
		req.Remark,
	)
	if err != nil {
		writeAgentModelError(c, err)
		return
	}
	if !replayed {
		model.RecordAgentAuditLog(c, model.RecordAgentAuditParams{
			AgentID:       agentID,
			ActorUserID:   c.GetInt("id"),
			ActorUsername: c.GetString("username"),
			ActorRole:     actorRole,
			Action:        "agent.fund",
			TargetType:    "agent",
			TargetID:      strconv.FormatInt(agentID, 10),
			After:         ledger,
		})
	}
	common.ApiSuccess(c, gin.H{
		"ledger":   ledger,
		"replayed": replayed,
	})
}

func AdminGetReservedPrefixes(c *gin.Context) {
	builtin, envConfigured, merged := agent_setting.GetReservedPrefixes()
	common.ApiSuccess(c, gin.H{
		"root_domain":    agent_setting.RootDomain(),
		"primary_domain": agent_setting.PrimaryDomain(),
		"builtin":        builtin,
		"env_configured": envConfigured,
		"merged":         merged,
	})
}

func AdminGetAgentAuditLogs(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	agentID, _ := strconv.ParseInt(c.Query("agent_id"), 10, 64)
	startTs, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTs, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	rows, total, err := model.ListAgentAuditLogs(model.AgentAuditFilter{
		AgentID:        agentID,
		Action:         strings.TrimSpace(c.Query("action")),
		StartTimestamp: startTs,
		EndTimestamp:   endTs,
	}, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(rows)
	common.ApiSuccess(c, pageInfo)
}

func roleNameForAudit(role int) string {
	switch {
	case role >= common.RoleRootUser:
		return "root"
	case role >= common.RoleAdminUser:
		return "admin"
	default:
		return "agent"
	}
}

func writeAgentModelError(c *gin.Context, err error) {
	var valErr *model.AgentValidationError
	if errors.As(err, &valErr) {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage(valErr.Message))
		return
	}
	switch {
	case errors.Is(err, model.ErrAgentNotFound), errors.Is(err, model.ErrAgentSubUserNotFound), errors.Is(err, model.ErrAgentPricingTemplateNotFound):
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("Agent resource not found"))
	case errors.Is(err, agent_setting.ErrInvalidSubdomainPrefix):
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid subdomain prefix"))
	case errors.Is(err, agent_setting.ErrReservedSubdomainPrefix):
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Subdomain prefix is reserved"))
	case errors.Is(err, model.ErrAgentSubdomainTaken):
		common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("Subdomain prefix is already in use"))
	case errors.Is(err, model.ErrAgentAlreadyExists):
		common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("User is already an agent"))
	case errors.Is(err, model.ErrAgentInvalidUser):
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Target user cannot become an agent"))
	case errors.Is(err, model.ErrAgentUserNegativeQuota):
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Target user has a negative wallet balance"))
	case errors.Is(err, model.ErrAgentUserHasActiveSubscription):
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Target user has an active platform subscription"))
	case errors.Is(err, model.ErrAgentUserHasPendingTopUp):
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Target user has a pending platform top-up order"))
	case errors.Is(err, model.ErrAgentUserHasPendingSubscriptionOrder):
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Target user has a pending platform subscription order"))
	case errors.Is(err, model.ErrAgentUserHasPendingTask):
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Target user has in-progress async tasks"))
	case errors.Is(err, model.ErrAgentSubUserWhitelistExceedsAgent):
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Sub-user allowed models and groups must be within the agent whitelist"))
	case errors.Is(err, model.ErrAgentInactive):
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Agent is not active"))
	case errors.Is(err, model.ErrAgentIdempotencyConflict):
		common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("Idempotency key conflict"))
	case errors.Is(err, model.ErrAgentInsufficientBalance):
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Insufficient wallet balance"))
	case errors.Is(err, model.ErrAgentRecallExceedsTransferred):
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Recall amount exceeds net quota transferred by agent"))
	case errors.Is(err, model.ErrAgentSubUserLimitExceeded):
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Agent sub-user limit exceeded"))
	case errors.Is(err, model.ErrAgentPricingTemplateInUse):
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Pricing template is default or bound to sub-users"))
	case errors.Is(err, model.ErrAgentPricingVersionConflict):
		common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("Pricing template was modified concurrently, please refresh"))
	case errors.Is(err, model.ErrWalletQuotaLimitExceeded):
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Wallet quota exceeds the maximum limit"))
	case errors.Is(err, model.ErrAgentApplicationDisabled):
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Agent self-application is currently disabled"))
	case errors.Is(err, model.ErrAgentApplicationNotFound):
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("Agent application not found"))
	case errors.Is(err, model.ErrAgentApplicationAlreadyProcessed):
		common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("Agent application has already been processed"))
	case errors.Is(err, model.ErrAgentApplicationPendingExists):
		common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("You already have a pending agent application"))
	case errors.Is(err, model.ErrAgentApplicationInCooldown):
		common.ApiErrorStatus(c, http.StatusTooManyRequests, common.NewMessage("Please wait until the rejection cooldown ends before reapplying"))
	case errors.Is(err, model.ErrAgentApplicationMinQuotaNotMet):
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Account balance does not meet the minimum requirement for agent application"))
	case errors.Is(err, model.ErrAgentApplicationMinUsedNotMet):
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Historical usage does not meet the minimum requirement for agent application"))
	case errors.Is(err, model.ErrAgentApplicationEmailRequired):
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Please bind an email address to your account before applying"))
	default:
		common.ApiError(c, err)
	}
}
