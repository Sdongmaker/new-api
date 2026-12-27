package controller

import (
	"fmt"
	"html"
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

type submitAgentApplicationRequest struct {
	DesiredName   string `json:"desired_name"`
	DesiredPrefix string `json:"desired_prefix"`
	ContactInfo   string `json:"contact_info"`
	ApplyReason   string `json:"apply_reason"`
}

type adminApproveAgentApplicationRequest struct {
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

	cleanName, err := service.ValidateAgentBrandName(req.DesiredName)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}
	if cleanName == "" {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Desired agent name is required"))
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
		UserID:        c.GetInt("id"),
		DesiredName:   cleanName,
		DesiredPrefix: req.DesiredPrefix,
		ContactInfo:   cleanContact,
		ApplyReason:   cleanReason,
	})
	if err != nil {
		writeAgentModelError(c, err)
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
	if len(strings.TrimSpace(req.LogoURL)) > 512 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Logo URL exceeds the maximum allowed length"))
		return
	}
	cleanLogo, err := service.ValidateAgentHTTPSURL(req.LogoURL, "Logo URL must be a valid HTTPS URL")
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}
	req.LogoURL = cleanLogo
	sanitizedFooter, err := service.SanitizeAgentFooterHTML(req.FooterHTML)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}
	cleanName, err := service.ValidateAgentBrandName(req.Name)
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
		ApplicationID:                 appID,
		Name:                          cleanName,
		SubdomainPrefix:               req.SubdomainPrefix,
		BrandName:                     cleanBrand,
		LogoURL:                       req.LogoURL,
		FooterHTML:                    sanitizedFooter,
		ContactInfo:                   cleanContact,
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
