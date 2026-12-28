package controller

import (
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

type submitAgentApplicationRequest struct {
	DesiredName      string `json:"desired_name"`
	DesiredBrandName string `json:"desired_brand_name"`
	DesiredPrefix    string `json:"desired_prefix"`
	DesiredLogoURL   string `json:"desired_logo_url"`
	ContactInfo      string `json:"contact_info"`
	ApplyReason      string `json:"apply_reason"`
}

type adminApproveAgentApplicationRequest struct {
	Name                    string   `json:"name"`
	SubdomainPrefix         string   `json:"subdomain_prefix"`
	BrandName               string   `json:"brand_name"`
	LogoURL                 *string  `json:"logo_url"`
	FooterHTML              string   `json:"footer_html"`
	ContactInfo             string   `json:"contact_info"`
	DefaultWholesaleRatio   string   `json:"default_wholesale_ratio"`
	AllowedModels           []string `json:"allowed_models"`
	AllowedGroups           []string `json:"allowed_groups"`
	DefaultSubUserGroup     string   `json:"default_sub_user_group"`
	AllowSelfRegister       *int     `json:"allow_self_register"`
	AllowSubOnlineTopUp     *bool    `json:"allow_sub_online_topup"`
	AllowSelfOnlineTopUp    *bool    `json:"allow_self_online_topup"`
	AllowCreateSubAgent     *int     `json:"allow_create_sub_agent"`
	MaxSubAgents            *int     `json:"max_sub_agents"`
	EnforceAPIHostIsolation *int     `json:"enforce_api_host_isolation"`
	RegisterWelcomeQuota    int64    `json:"register_welcome_quota"`
	MaxSubUsers             int      `json:"max_sub_users"`
	Remark                  string   `json:"remark"`
	ReviewRemark            string   `json:"review_remark"`
	InitialFundQuota        int64    `json:"initial_fund_quota"`
	IdempotencyKey          string   `json:"idempotency_key"`
}

type adminRejectAgentApplicationRequest struct {
	ReviewRemark string `json:"review_remark"`
}

func requirePrimaryDomainForApplication(c *gin.Context) bool {
	if !agent_setting.IsEnabled() {
		return true
	}
	domainCtx := service.GetAgentDomainContext(c)
	if domainCtx != nil && domainCtx.Kind != service.DomainKindPrimary {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Agent application is only available on the primary site"))
		return false
	}
	return true
}

func AgentGetApplicationEligibility(c *gin.Context) {
	if !requirePrimaryDomainForApplication(c) {
		return
	}
	eligibility, err := model.CheckAgentApplicationEligibility(c.GetInt("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, eligibility)
}

func AgentCheckApplicationAvailability(c *gin.Context) {
	if !requirePrimaryDomainForApplication(c) {
		return
	}
	if !agent_setting.IsSelfApplyEnabled() {
		writeAgentModelError(c, model.ErrAgentApplicationDisabled)
		return
	}
	userID := c.GetInt("id")
	if userID <= 0 || c.GetInt("role") != common.RoleCommonUser {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Only regular accounts can apply to become an agent"))
		return
	}
	if err := model.CheckAgentApplicationProbeEligibility(userID); err != nil {
		switch {
		case errors.Is(err, model.ErrAgentApplicationDisabled):
			writeAgentModelError(c, err)
		case errors.Is(err, model.ErrAgentApplicationMinQuotaNotMet):
			common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Account balance does not meet the minimum requirement for agent application"))
		case errors.Is(err, model.ErrAgentApplicationMinUsedNotMet):
			common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Historical usage does not meet the minimum requirement for agent application"))
		case errors.Is(err, model.ErrAgentApplicationEmailRequired):
			common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Please bind an email address to your account before applying"))
		case errors.Is(err, model.ErrAgentInvalidUser):
			common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Account is not eligible to apply"))
		default:
			common.ApiError(c, err)
		}
		return
	}

	rawPrefix := strings.TrimSpace(c.Query("prefix"))
	rawName := strings.TrimSpace(c.Query("name"))
	rawBrand := strings.TrimSpace(c.Query("brand_name"))

	params := model.CheckAgentApplicationAvailabilityParams{
		Prefix: rawPrefix,
	}
	var nameInvalidResult *model.FieldAvailabilityResult
	if rawName != "" {
		cleanName, nameErr := service.ValidateAgentName(rawName)
		if nameErr != nil {
			nameInvalidResult = &model.FieldAvailabilityResult{
				Available: false,
				Reason:    model.AvailabilityReasonInvalid,
				Message:   nameErr.Error(),
			}
		} else if cleanName == "" {
			nameInvalidResult = &model.FieldAvailabilityResult{
				Available: false,
				Reason:    model.AvailabilityReasonInvalid,
				Message:   "Desired agent name is required",
			}
		} else {
			params.Name = cleanName
		}
	}

	var brandInvalidResult *model.FieldAvailabilityResult
	if rawBrand != "" {
		cleanBrand, brandErr := service.ValidateAgentBrandName(rawBrand)
		if brandErr != nil {
			brandInvalidResult = &model.FieldAvailabilityResult{
				Available: false,
				Reason:    model.AvailabilityReasonInvalid,
				Message:   brandErr.Error(),
			}
		} else if cleanBrand == "" {
			brandInvalidResult = &model.FieldAvailabilityResult{
				Available: false,
				Reason:    model.AvailabilityReasonInvalid,
				Message:   "Brand name is invalid",
			}
		} else {
			params.BrandName = cleanBrand
		}
	}

	result, err := model.CheckAgentApplicationAvailability(params)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if nameInvalidResult != nil {
		result.Name = nameInvalidResult
	}
	if brandInvalidResult != nil {
		result.BrandName = brandInvalidResult
	}
	common.ApiSuccess(c, result)
}

func AgentListMyApplications(c *gin.Context) {
	if !requirePrimaryDomainForApplication(c) {
		return
	}
	items, err := model.ListMyAgentApplications(c.GetInt("id"), 20)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"items": items,
	})
}

func AgentSubmitApplication(c *gin.Context) {
	if !requirePrimaryDomainForApplication(c) {
		return
	}
	var req submitAgentApplicationRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}

	cleanName, err := service.ValidateAgentName(req.DesiredName)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}
	if cleanName == "" {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Desired agent name is required"))
		return
	}
	cleanBrandName, err := service.ValidateAgentBrandName(req.DesiredBrandName)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}
	if utf8.RuneCountInString(strings.TrimSpace(req.DesiredLogoURL)) > 512 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Logo URL exceeds the maximum allowed length"))
		return
	}
	cleanLogoURL, err := service.ValidateAgentHTTPSURL(req.DesiredLogoURL, "Logo URL must be a valid HTTPS URL")
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}
	cleanContact, err := service.ValidateAgentContactInfo(req.ContactInfo)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}
	if cleanContact == "" {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Contact info is required"))
		return
	}
	cleanReason, err := service.ValidateAgentApplyReason(req.ApplyReason)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}

	app, err := model.SubmitAgentApplicationTx(model.SubmitAgentApplicationParams{
		UserID:           c.GetInt("id"),
		DesiredName:      cleanName,
		DesiredBrandName: cleanBrandName,
		DesiredPrefix:    req.DesiredPrefix,
		DesiredLogoURL:   cleanLogoURL,
		ContactInfo:      cleanContact,
		ApplyReason:      cleanReason,
	})
	if err != nil {
		writeAgentApplicationSubmitError(c, err)
		return
	}

	model.RecordAgentAuditLog(c, model.RecordAgentAuditParams{
		AgentID:       0,
		ActorUserID:   c.GetInt("id"),
		ActorUsername: c.GetString("username"),
		ActorRole:     "user",
		Action:        "agent_application.submit",
		TargetType:    "agent_application",
		TargetID:      strconv.FormatInt(app.ID, 10),
		After:         app,
	})
	common.ApiSuccess(c, app)
}

func writeAgentApplicationSubmitError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, model.ErrAgentSubdomainTaken):
		common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("Subdomain prefix is already in use"), gin.H{
			"code":  "AGENT_SUBDOMAIN_TAKEN",
			"field": "desired_prefix",
		})
	case errors.Is(err, model.ErrAgentNameTaken):
		common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("Agent name is already in use"), gin.H{
			"code":  "AGENT_NAME_TAKEN",
			"field": "desired_name",
		})
	case errors.Is(err, model.ErrAgentBrandNameTaken):
		common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("Brand name is already in use"), gin.H{
			"code":  "AGENT_BRAND_NAME_TAKEN",
			"field": "desired_brand_name",
		})
	default:
		writeAgentModelError(c, err)
	}
}

func AgentWithdrawApplication(c *gin.Context) {
	if !requirePrimaryDomainForApplication(c) {
		return
	}
	appID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || appID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	before, after, err := model.WithdrawAgentApplicationTx(appID, c.GetInt("id"))
	if err != nil {
		writeAgentModelError(c, err)
		return
	}
	model.RecordAgentAuditLog(c, model.RecordAgentAuditParams{
		AgentID:       0,
		ActorUserID:   c.GetInt("id"),
		ActorUsername: c.GetString("username"),
		ActorRole:     "user",
		Action:        "agent_application.withdraw",
		TargetType:    "agent_application",
		TargetID:      strconv.FormatInt(after.ID, 10),
		Before:        before,
		After:         after,
	})
	common.ApiSuccess(c, after)
}

func AgentAbandonPendingOrders(c *gin.Context) {
	if !requirePrimaryDomainForApplication(c) {
		return
	}
	if !agent_setting.IsSelfApplyEnabled() {
		writeAgentModelError(c, model.ErrAgentApplicationDisabled)
		return
	}
	if c.Request.Body == nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	var rawPayload map[string]common.RawMessage
	if err := common.DecodeJsonBody(io.LimitReader(c.Request.Body, 4096), &rawPayload); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	rawConfirm, ok := rawPayload["confirm_unpaid"]
	if !ok || len(rawPayload) != 1 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	var confirmUnpaid bool
	if err := common.Unmarshal(rawConfirm, &confirmUnpaid); err != nil || !confirmUnpaid {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Confirmation that orders are unpaid is required"))
		return
	}

	userID := c.GetInt("id")
	if userID <= 0 || c.GetInt("role") != common.RoleCommonUser {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Account is not eligible to apply"))
		return
	}

	res, err := model.AbandonAgentApplicationPendingOrdersTx(userID)
	if err != nil {
		if errors.Is(err, model.ErrAgentAbandonOrdersNotAllowed) {
			common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Account is not eligible to apply"))
			return
		}
		writeAgentModelError(c, err)
		return
	}

	model.RecordAgentAuditLog(c, model.RecordAgentAuditParams{
		AgentID:       0,
		ActorUserID:   userID,
		ActorUsername: c.GetString("username"),
		ActorRole:     "user",
		Action:        "agent_application.abandon_pending_orders",
		TargetType:    "user",
		TargetID:      strconv.Itoa(userID),
		After: gin.H{
			"expired_top_ups":              res.ExpiredTopUps,
			"expired_subscription_orders":  res.ExpiredSubscriptionOrders,
			"top_up_trade_nos":             res.TopUpTradeNos,
			"subscription_order_trade_nos": res.SubscriptionOrderTradeNos,
		},
	})

	common.ApiSuccess(c, gin.H{
		"expired_top_ups":             res.ExpiredTopUps,
		"expired_subscription_orders": res.ExpiredSubscriptionOrders,
	})
}

func AdminListAgentApplications(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	items, total, pendingCount, err := model.ListAdminAgentApplications(model.AgentApplicationListFilter{
		Status:  strings.TrimSpace(c.Query("status")),
		Keyword: c.Query("keyword"),
	}, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"page":          pageInfo.GetPage(),
		"page_size":     pageInfo.GetPageSize(),
		"total":         total,
		"items":         items,
		"pending_count": pendingCount,
	})
}

func AdminApproveAgentApplication(c *gin.Context) {
	appID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || appID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var req adminApproveAgentApplicationRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var logoURLPtr *string
	if req.LogoURL != nil {
		if utf8.RuneCountInString(strings.TrimSpace(*req.LogoURL)) > 512 {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Logo URL exceeds the maximum allowed length"))
			return
		}
		cleanLogo, err := service.ValidateAgentHTTPSURL(*req.LogoURL, "Logo URL must be a valid HTTPS URL")
		if err != nil {
			common.ApiErrorStatus(c, http.StatusBadRequest, err)
			return
		}
		logoURLPtr = &cleanLogo
	}
	sanitizedFooter, err := service.SanitizeAgentFooterHTML(req.FooterHTML)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}
	cleanName, err := service.ValidateAgentName(req.Name)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}
	if cleanName == "" {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Agent name is required"))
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
	cleanRemark, err := service.ValidateAgentReviewRemark(req.Remark)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}
	cleanReviewRemark, err := service.ValidateAgentReviewRemark(req.ReviewRemark)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}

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
	res, err := model.ApproveAgentApplicationTx(model.ApproveAgentApplicationParams{
		ApplicationID:   appID,
		Name:            cleanName,
		SubdomainPrefix: req.SubdomainPrefix,
		BrandName:       cleanBrand,
		LogoURL:         logoURLPtr,
		ValidateLogoURL: func(raw string) (string, error) {
			return service.ValidateAgentHTTPSURL(raw, "Logo URL must be a valid HTTPS URL")
		},
		FooterHTML:                    sanitizedFooter,
		ContactInfo:                   cleanContact,
		DefaultWholesaleRatio:         ratio,
		DefaultWholesaleRatioExplicit: ratioExplicit,
		AllowedModels:                 req.AllowedModels,
		AllowedGroups:                 req.AllowedGroups,
		DefaultSubUserGroup:           req.DefaultSubUserGroup,
		AllowSelfRegister:             allowSelfReg,
		AllowSubOnlineTopUp:           req.AllowSubOnlineTopUp,
		AllowSelfOnlineTopUp:          req.AllowSelfOnlineTopUp,
		AllowCreateSubAgent:           req.AllowCreateSubAgent,
		MaxSubAgents:                  req.MaxSubAgents,
		EnforceAPIHostIsolation:       enforceIsolation,
		RegisterWelcomeQuota:          req.RegisterWelcomeQuota,
		MaxSubUsers:                   req.MaxSubUsers,
		Remark:                        cleanRemark,
		ReviewRemark:                  cleanReviewRemark,
		InitialFundQuota:              req.InitialFundQuota,
		IdempotencyKey:                req.IdempotencyKey,
		ReviewerUserID:                c.GetInt("id"),
		ReviewerRole:                  actorRole,
	})
	if err != nil {
		writeAgentModelError(c, err)
		return
	}

	_ = service.InvalidateAgentDomainCache(c.Request.Context())
	model.RecordAgentAuditLog(c, model.RecordAgentAuditParams{
		AgentID:       res.Agent.ID,
		ActorUserID:   c.GetInt("id"),
		ActorUsername: c.GetString("username"),
		ActorRole:     actorRole,
		Action:        "agent_application.approve",
		TargetType:    "agent_application",
		TargetID:      strconv.FormatInt(res.AfterApplication.ID, 10),
		Before:        res.BeforeApplication,
		After: gin.H{
			"application": res.AfterApplication,
			"agent":       buildAgentAuditSnapshot(res.Agent),
			"fund_ledger": res.FundLedger,
		},
	})

	subdomainURL := "https://" + res.Agent.SubdomainPrefix + "." + agent_setting.RootDomain()
	notifyAgentApplicationResultAsync(res.User, true, subdomainURL, res.AfterApplication.ReviewRemark)

	summary := buildAdminAgentSummary(res.Agent)
	if res.User != nil {
		summary.Username = res.User.Username
		summary.WalletQuota = int64(res.User.Quota)
	}
	common.ApiSuccess(c, gin.H{
		"application": res.AfterApplication,
		"agent":       summary,
		"fund_ledger": res.FundLedger,
	})
}

func AdminRejectAgentApplication(c *gin.Context) {
	appID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || appID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var req adminRejectAgentApplicationRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	cleanReviewRemark, err := service.ValidateAgentReviewRemark(req.ReviewRemark)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}

	before, after, applicant, err := model.RejectAgentApplicationTx(appID, c.GetInt("id"), cleanReviewRemark)
	if err != nil {
		writeAgentModelError(c, err)
		return
	}
	model.RecordAgentAuditLog(c, model.RecordAgentAuditParams{
		AgentID:       0,
		ActorUserID:   c.GetInt("id"),
		ActorUsername: c.GetString("username"),
		ActorRole:     roleNameForAudit(c.GetInt("role")),
		Action:        "agent_application.reject",
		TargetType:    "agent_application",
		TargetID:      strconv.FormatInt(after.ID, 10),
		Before:        before,
		After:         after,
	})

	notifyAgentApplicationResultAsync(applicant, false, "", after.ReviewRemark)
	common.ApiSuccess(c, after)
}

func isAgentEmailNotificationConfigured() bool {
	common.OptionMapRWMutex.RLock()
	provider := common.OptionMap["EmailProvider"]
	resendKey := common.OptionMap["ResendApiKey"]
	smtpServer := common.SMTPServer
	smtpAccount := common.SMTPAccount
	common.OptionMapRWMutex.RUnlock()

	if provider == "resend" {
		return strings.TrimSpace(resendKey) != ""
	}
	return strings.TrimSpace(smtpServer) != "" && strings.TrimSpace(smtpAccount) != ""
}

func notifyAgentApplicationResultAsync(user *model.User, approved bool, subdomainURL string, reviewRemark string) {
	if user == nil || !isAgentEmailNotificationConfigured() {
		return
	}
	receiver := strings.TrimSpace(user.Email)
	if receiver == "" || strings.ContainsAny(receiver, "\r\n;") {
		return
	}
	username := html.EscapeString(user.Username)
	safeRemark := html.EscapeString(strings.TrimSpace(reviewRemark))
	safeURL := html.EscapeString(strings.TrimSpace(subdomainURL))

	var subject, body string
	if approved {
		subject = "Agent Application Approved"
		body = fmt.Sprintf("<p>Hello %s,</p><p>Your agent application has been approved.</p><p>Dedicated portal URL: %s</p>", username, safeURL)
		if safeRemark != "" {
			body += fmt.Sprintf("<p>Remark: %s</p>", safeRemark)
		}
	} else {
		subject = "Agent Application Rejected"
		body = fmt.Sprintf("<p>Hello %s,</p><p>Your agent application was not approved.</p>", username)
		if safeRemark != "" {
			body += fmt.Sprintf("<p>Reason: %s</p>", safeRemark)
		}
	}

	go func() {
		defer func() {
			if r := recover(); r != nil {
				common.SysError(common.LogText("panic while sending agent application email: %v", r))
			}
		}()
		if err := common.SendEmail(subject, receiver, body); err != nil {
			common.SysLog(common.LogText("agent application notification email failed for %s: %s", receiver, err.Error()))
		}
	}()
}
