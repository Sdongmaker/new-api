package controller

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/gin-gonic/gin"
)

type agentCreateSubUserRequest struct {
	Username             string   `json:"username"`
	DisplayName          string   `json:"display_name"`
	Password             string   `json:"password"`
	Email                string   `json:"email"`
	PricingTemplateID    int64    `json:"pricing_template_id"`
	AllowedModels        []string `json:"allowed_models"`
	AllowedGroups        []string `json:"allowed_groups"`
	DailyQuotaLimit      int64    `json:"daily_quota_limit"`
	TotalQuotaLimit      int64    `json:"total_quota_limit"`
	Remark               string   `json:"remark"`
	InitialTransferQuota int64    `json:"initial_transfer_quota"`
	IdempotencyKey       string   `json:"idempotency_key"`
}

type agentUpdateSubUserRequest struct {
	Status            *int      `json:"status"`
	PricingTemplateID *int64    `json:"pricing_template_id"`
	AllowedModels     *[]string `json:"allowed_models"`
	AllowedGroups     *[]string `json:"allowed_groups"`
	DailyQuotaLimit   *int64    `json:"daily_quota_limit"`
	TotalQuotaLimit   *int64    `json:"total_quota_limit"`
	Remark            *string   `json:"remark"`
}

type agentResetSubUserPasswordRequest struct {
	Password string `json:"password"`
}

type agentTransferQuotaRequest struct {
	Amount         int64  `json:"amount"`
	IdempotencyKey string `json:"idempotency_key"`
	Remark         string `json:"remark"`
}

type agentUpdateSiteConfigRequest struct {
	BrandName               *string                  `json:"brand_name"`
	LogoURL                 *string                  `json:"logo_url"`
	FooterHTML              *string                  `json:"footer_html"`
	ContactInfo             *string                  `json:"contact_info"`
	AllowSelfRegister       *int                     `json:"allow_self_register"`
	DefaultTemplateID       *int64                   `json:"default_template_id"`
	RegisterWelcomeQuota    *int64                   `json:"register_welcome_quota"`
	EnforceAPIHostIsolation *int                     `json:"enforce_api_host_isolation"`
	PortalConfig            *model.AgentPortalConfig `json:"portal_config"`
	ResetPortalConfig       *bool                    `json:"reset_portal_config"`
}

// serveAgentRevalidatedJSON serves subdomain-scoped public content with
// Vary: Accept-Encoding, Host to prevent cross-subdomain proxy/CDN cache mixing.
func serveAgentRevalidatedJSON(c *gin.Context, content string) {
	body, err := common.Marshal(publicContentResponse{
		Success: true,
		Message: "",
		Data:    content,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	etag := common.ETagFor(etagVersionPublicContent, content)
	c.Header("ETag", etag)
	c.Header("Cache-Control", "no-cache")
	c.Header("Vary", "Accept-Encoding, Host")
	if common.ETagMatches(c.GetHeader("If-None-Match"), etag) {
		c.Status(http.StatusNotModified)
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", body)
}

func AgentListSubUsers(c *gin.Context) {
	agent, ok := middleware.GetAgentFromContext(c)
	if !ok {
		common.ApiErrorT(c, "Unauthorized")
		return
	}
	pageInfo := common.GetPageQuery(c)
	status, _ := strconv.Atoi(c.Query("status"))
	tplID, _ := strconv.ParseInt(c.Query("pricing_template_id"), 10, 64)
	rows, total, err := model.ListAgentSubUsers(agent.ID, model.AgentSubUserListFilter{
		Status:            status,
		PricingTemplateID: tplID,
		Keyword:           c.Query("keyword"),
	}, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(rows)
	common.ApiSuccess(c, pageInfo)
}

func AgentCreateSubUser(c *gin.Context) {
	agent, ok := middleware.GetAgentFromContext(c)
	if !ok {
		common.ApiErrorT(c, "Unauthorized")
		return
	}
	var req agentCreateSubUserRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if req.InitialTransferQuota > 0 && strings.TrimSpace(req.IdempotencyKey) != "" {
		if _, err := model.ValidateIdempotencyKey(req.IdempotencyKey); err != nil {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid idempotency key"))
			return
		}
	}
	user, sub, ledger, err := model.CreateAgentSubUserTx(model.CreateAgentSubUserParams{
		AgentID:              agent.ID,
		Username:             req.Username,
		DisplayName:          req.DisplayName,
		Password:             req.Password,
		Email:                req.Email,
		Source:               model.AgentSubUserSourceCreate,
		PricingTemplateID:    req.PricingTemplateID,
		AllowedModels:        req.AllowedModels,
		AllowedGroups:        req.AllowedGroups,
		DailyQuotaLimit:      req.DailyQuotaLimit,
		TotalQuotaLimit:      req.TotalQuotaLimit,
		Remark:               req.Remark,
		InitialTransferQuota: req.InitialTransferQuota,
		TransferLedgerType:   model.AgentLedgerTypeTransferToSub,
		IdempotencyKey:       req.IdempotencyKey,
		OperatorUserID:       c.GetInt("id"),
		OperatorRole:         "agent",
	})
	if err != nil {
		writeAgentModelError(c, err)
		return
	}
	model.RecordAgentAuditLog(c, model.RecordAgentAuditParams{
		AgentID:       agent.ID,
		ActorUserID:   c.GetInt("id"),
		ActorUsername: c.GetString("username"),
		ActorRole:     "agent",
		Action:        "sub_user.create",
		TargetType:    "sub_user",
		TargetID:      strconv.Itoa(user.Id),
		After: gin.H{
			"user_id":                user.Id,
			"username":               user.Username,
			"pricing_template_id":    sub.PricingTemplateID,
			"initial_transfer_quota": req.InitialTransferQuota,
			"daily_quota_limit":      sub.DailyQuotaLimit,
			"total_quota_limit":      sub.TotalQuotaLimit,
		},
	})
	common.ApiSuccess(c, gin.H{
		"user_id":  user.Id,
		"username": user.Username,
		"sub_user": sub,
		"ledger":   ledger,
	})
}

func AgentUpdateSubUser(c *gin.Context) {
	agent, ok := middleware.GetAgentFromContext(c)
	if !ok {
		common.ApiErrorT(c, "Unauthorized")
		return
	}
	subUserID, err := strconv.Atoi(c.Param("user_id"))
	if err != nil || subUserID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var req agentUpdateSubUserRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	before, after, err := model.UpdateAgentSubUserTx(agent.ID, subUserID, model.UpdateAgentSubUserParams{
		Status:            req.Status,
		PricingTemplateID: req.PricingTemplateID,
		AllowedModels:     req.AllowedModels,
		AllowedGroups:     req.AllowedGroups,
		DailyQuotaLimit:   req.DailyQuotaLimit,
		TotalQuotaLimit:   req.TotalQuotaLimit,
		Remark:            req.Remark,
	})
	if err != nil {
		writeAgentModelError(c, err)
		return
	}
	model.RecordAgentAuditLog(c, model.RecordAgentAuditParams{
		AgentID:       agent.ID,
		ActorUserID:   c.GetInt("id"),
		ActorUsername: c.GetString("username"),
		ActorRole:     "agent",
		Action:        "sub_user.update",
		TargetType:    "sub_user",
		TargetID:      strconv.Itoa(subUserID),
		Before:        before,
		After:         after,
	})
	common.ApiSuccess(c, after)
}

func AgentResetSubUserPassword(c *gin.Context) {
	agent, ok := middleware.GetAgentFromContext(c)
	if !ok {
		common.ApiErrorT(c, "Unauthorized")
		return
	}
	subUserID, err := strconv.Atoi(c.Param("user_id"))
	if err != nil || subUserID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var req agentResetSubUserPasswordRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if err := model.ResetAgentSubUserPassword(agent.ID, subUserID, req.Password); err != nil {
		writeAgentModelError(c, err)
		return
	}
	model.RecordAgentAuditLog(c, model.RecordAgentAuditParams{
		AgentID:       agent.ID,
		ActorUserID:   c.GetInt("id"),
		ActorUsername: c.GetString("username"),
		ActorRole:     "agent",
		Action:        "sub_user.reset_password",
		TargetType:    "sub_user",
		TargetID:      strconv.Itoa(subUserID),
		After:         gin.H{"sessions_revoked": true},
	})
	common.ApiSuccessT(c, "Password reset successfully", nil)
}

func AgentTransferToSubUser(c *gin.Context) {
	handleAgentSubUserQuotaMove(c, "transfer", "sub_user.transfer")
}

func AgentRecallFromSubUser(c *gin.Context) {
	handleAgentSubUserQuotaMove(c, "recall", "sub_user.recall")
}

func handleAgentSubUserQuotaMove(c *gin.Context, action, auditAction string) {
	agent, ok := middleware.GetAgentFromContext(c)
	if !ok {
		common.ApiErrorT(c, "Unauthorized")
		return
	}
	subUserID, err := strconv.Atoi(c.Param("user_id"))
	if err != nil || subUserID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var req agentTransferQuotaRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	ledger, replayed, err := service.TransferAgentSubUserQuota(
		agent.ID,
		subUserID,
		action,
		req.Amount,
		req.IdempotencyKey,
		c.GetInt("id"),
		req.Remark,
	)
	if err != nil {
		writeAgentModelError(c, err)
		return
	}
	if !replayed {
		model.RecordAgentAuditLog(c, model.RecordAgentAuditParams{
			AgentID:       agent.ID,
			ActorUserID:   c.GetInt("id"),
			ActorUsername: c.GetString("username"),
			ActorRole:     "agent",
			Action:        auditAction,
			TargetType:    "sub_user",
			TargetID:      strconv.Itoa(subUserID),
			After:         ledger,
		})
	}
	common.ApiSuccess(c, gin.H{
		"ledger":   ledger,
		"replayed": replayed,
	})
}

func AgentGetSubUserLogs(c *gin.Context) {
	agent, ok := middleware.GetAgentFromContext(c)
	if !ok {
		common.ApiErrorT(c, "Unauthorized")
		return
	}
	subUserID, err := strconv.Atoi(c.Param("user_id"))
	if err != nil || subUserID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if _, err := model.GetAgentSubUserByAgentAndUserID(agent.ID, subUserID); err != nil {
		writeAgentModelError(c, err)
		return
	}
	pageInfo := common.GetPageQuery(c)
	filter := logFilterFromQuery(c, false)
	logs, total, err := model.GetUserLogs(subUserID, filter, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// Strip any upstream platform metadata (channel_id, channel_name, admin_info, upstream_model_name).
	for _, entry := range logs {
		entry.ChannelId = 0
		entry.ChannelName = ""
		entry.Other = sanitizeAgentSubUserLogOther(entry.Other)
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(logs)
	common.ApiSuccess(c, pageInfo)
}

func sanitizeAgentSubUserLogOther(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	var payload map[string]any
	if err := common.UnmarshalJsonStr(raw, &payload); err != nil {
		return ""
	}
	delete(payload, "admin_info")
	delete(payload, "root_info")
	delete(payload, "upstream_model_name")
	delete(payload, "is_model_mapped")
	delete(payload, "channel_id")
	delete(payload, "channel_name")
	b, err := common.Marshal(payload)
	if err != nil {
		return ""
	}
	return string(b)
}

func AgentListLedger(c *gin.Context) {
	agent, ok := middleware.GetAgentFromContext(c)
	if !ok {
		common.ApiErrorT(c, "Unauthorized")
		return
	}
	pageInfo := common.GetPageQuery(c)
	subUserID, _ := strconv.Atoi(c.Query("sub_user_id"))
	startTs, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTs, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	rows, total, err := model.ListAgentLedgers(agent.ID, model.AgentLedgerFilter{
		Type:           strings.TrimSpace(c.Query("type")),
		SubUserID:      subUserID,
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

func AgentGetSiteConfig(c *gin.Context) {
	agent, ok := middleware.GetAgentFromContext(c)
	if !ok {
		common.ApiErrorT(c, "Unauthorized")
		return
	}
	chain, chainErr := model.GetAgentAncestorChain(model.DB, agent.ID)
	if chainErr != nil || len(chain) == 0 {
		if chainErr == nil {
			chainErr = model.ErrAgentNotFound
		}
		writeAgentModelError(c, chainErr)
		return
	}
	effStatus := service.ResolveEffectiveAgentStatus(chain)
	effAllowSubOnlineTopUp := true
	for _, a := range chain {
		if a != nil && !a.AllowsSubOnlineTopUp() {
			effAllowSubOnlineTopUp = false
			break
		}
	}
	effAllowSelfOnlineTopUp := agent.AllowsSelfOnlineTopUp() && effStatus == model.AgentStatusActive
	subdomainURL := "https://" + agent.SubdomainPrefix + "." + agent_setting.RootDomain()
	common.ApiSuccess(c, gin.H{
		"agent_id":                          agent.ID,
		"code":                              agent.Code,
		"level":                             agent.EffectiveLevel(),
		"parent_agent_id":                   agent.ParentAgentID,
		"status":                            agent.Status,
		"effective_status":                  effStatus,
		"subdomain_prefix":                  agent.SubdomainPrefix,
		"subdomain_url":                     subdomainURL,
		"api_base_url":                      subdomainURL + "/v1",
		"brand_name":                        agent.BrandName,
		"logo_url":                          agent.LogoURL,
		"footer_html":                       agent.FooterHTML,
		"contact_info":                      agent.ContactInfo,
		"allow_self_register":               agent.AllowSelfRegister,
		"allow_sub_online_topup":            agent.AllowsSubOnlineTopUp(),
		"allow_self_online_topup":           agent.AllowsSelfOnlineTopUp(),
		"effective_allow_sub_online_topup":  effAllowSubOnlineTopUp,
		"effective_allow_self_online_topup": effAllowSelfOnlineTopUp,
		"default_template_id":               agent.DefaultTemplateID,
		"register_welcome_quota":            agent.RegisterWelcomeQuota,
		"enforce_api_host_isolation":        agent.EnforceAPIHostIsolation,
		"agent_oauth_enabled":               agent_setting.OAuthEnabled(),
		"portal_config":                     model.AgentPortalConfig(agent.PortalConfig).WithDefaults(),
	})
}

func AgentUpdateSiteConfig(c *gin.Context) {
	agent, ok := middleware.GetAgentFromContext(c)
	if !ok {
		common.ApiErrorT(c, "Unauthorized")
		return
	}
	var req agentUpdateSiteConfigRequest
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
	var portalConfigPtr *model.AgentPortalConfig
	if req.ResetPortalConfig != nil && *req.ResetPortalConfig {
		def := model.DefaultAgentPortalConfig()
		portalConfigPtr = &def
	} else if req.PortalConfig != nil {
		sanitizedPortal, err := service.SanitizeAndValidateAgentPortalConfig(req.PortalConfig)
		if err != nil {
			common.ApiErrorStatus(c, http.StatusBadRequest, err)
			return
		}
		portalConfigPtr = &sanitizedPortal
	}
	before, after, err := model.UpdateAgentTx(agent.ID, model.UpdateAgentParams{
		BrandName:               req.BrandName,
		LogoURL:                 req.LogoURL,
		FooterHTML:              req.FooterHTML,
		ContactInfo:             req.ContactInfo,
		PortalConfig:            portalConfigPtr,
		AllowSelfRegister:       req.AllowSelfRegister,
		DefaultTemplateID:       req.DefaultTemplateID,
		RegisterWelcomeQuota:    req.RegisterWelcomeQuota,
		EnforceAPIHostIsolation: req.EnforceAPIHostIsolation,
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
		ActorRole:     "agent",
		Action:        "domain.update",
		TargetType:    "domain",
		TargetID:      strconv.FormatInt(agent.ID, 10),
		Before:        buildAgentAuditSnapshot(before),
		After:         buildAgentAuditSnapshot(after),
	})
	subdomainURL := "https://" + after.SubdomainPrefix + "." + agent_setting.RootDomain()
	common.ApiSuccess(c, gin.H{
		"agent_id":                   after.ID,
		"subdomain_prefix":           after.SubdomainPrefix,
		"subdomain_url":              subdomainURL,
		"api_base_url":               subdomainURL + "/v1",
		"brand_name":                 after.BrandName,
		"logo_url":                   after.LogoURL,
		"footer_html":                after.FooterHTML,
		"contact_info":               after.ContactInfo,
		"allow_self_register":        after.AllowSelfRegister,
		"allow_sub_online_topup":     after.AllowsSubOnlineTopUp(),
		"default_template_id":        after.DefaultTemplateID,
		"register_welcome_quota":     after.RegisterWelcomeQuota,
		"enforce_api_host_isolation": after.EnforceAPIHostIsolation,
		"agent_oauth_enabled":        agent_setting.OAuthEnabled(),
		"portal_config":              model.AgentPortalConfig(after.PortalConfig).WithDefaults(),
	})
}

func AgentListAuditLogs(c *gin.Context) {
	agent, ok := middleware.GetAgentFromContext(c)
	if !ok {
		common.ApiErrorT(c, "Unauthorized")
		return
	}
	pageInfo := common.GetPageQuery(c)
	startTs, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTs, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	rows, total, err := model.ListAgentAuditLogs(model.AgentAuditFilter{
		AgentID:        agent.ID,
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
