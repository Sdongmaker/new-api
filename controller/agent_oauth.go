package controller

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"html"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type agentOAuthStartRequest struct {
	Provider string          `json:"provider"`
	Intent   string          `json:"intent"`
	Scope    string          `json:"scope,omitempty"`
	Context  json.RawMessage `json:"context,omitempty"`
}

type agentOAuthExchangeRequest struct {
	Ticket string `json:"ticket"`
}

const agentOAuthNonceCookiePath = "/api/agent/oauth/exchange"

func setAgentOAuthBrowserNonceCookie(c *gin.Context, nonce string) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     service.AgentOAuthBrowserNonceCookie,
		Value:    nonce,
		Path:     agentOAuthNonceCookiePath,
		MaxAge:   int((service.AgentOAuthStartTTL + service.AgentOAuthTicketTTL).Seconds()),
		HttpOnly: true,
		Secure:   common.SessionCookieSecure,
		SameSite: http.SameSiteStrictMode,
	})
}

func clearAgentOAuthBrowserNonceCookie(c *gin.Context) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     service.AgentOAuthBrowserNonceCookie,
		Value:    "",
		Path:     agentOAuthNonceCookiePath,
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   common.SessionCookieSecure,
		SameSite: http.SameSiteStrictMode,
	})
}

// AgentOAuthStart initiates a brokered custom OAuth flow from an active agent
// subdomain (POST /api/agent/oauth/start). The target host and agent ID are
// derived strictly from server-side domain resolution, and a host-only HttpOnly
// browser-binding nonce cookie binds the initiating browser to /exchange.
func AgentOAuthStart(c *gin.Context) {
	if !agent_setting.IsEnabled() || !agent_setting.OAuthEnabled() {
		writeAccountStatusError(c, http.StatusForbidden, "Third-party login is disabled on this site")
		return
	}
	domainCtx := service.GetAgentDomainContext(c)
	if domainCtx == nil || domainCtx.Kind != service.DomainKindAgent || domainCtx.Snapshot == nil {
		writeAccountStatusError(c, http.StatusForbidden, "Agent subdomain OAuth is only available on agent sites")
		return
	}

	targetAgent, _, authoritativeHost, err := service.ResolveActiveAgentForOAuth(domainCtx.AgentID)
	if err != nil {
		if errors.Is(err, service.ErrAgentOAuthDisabled) {
			writeAccountStatusError(c, http.StatusForbidden, "Third-party login is disabled on this site")
			return
		}
		writeAccountStatusError(c, http.StatusForbidden, "Agent site is unavailable")
		return
	}

	var req agentOAuthStartRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	req.Provider = strings.TrimSpace(req.Provider)
	req.Intent = strings.TrimSpace(req.Intent)
	if req.Intent == "" {
		req.Intent = model.AuthFlowIntentLogin
	}
	if (req.Intent != model.AuthFlowIntentLogin && req.Intent != model.AuthFlowIntentBind && req.Intent != model.AuthFlowIntentVerify) ||
		(req.Intent != model.AuthFlowIntentVerify && (strings.TrimSpace(req.Scope) != "" || len(req.Context) != 0)) {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}

	provider, err := service.LookupEnabledAgentOAuthProvider(req.Provider)
	if err != nil {
		writeAccountStatusError(c, http.StatusBadRequest, "Unknown OAuth provider")
		return
	}

	userID := 0
	sessionID := ""
	flowPayload := service.AgentOAuthStartPayload{
		TargetAgentID: targetAgent.ID,
		TargetHost:    authoritativeHost,
	}
	bindingStarted := false

	if req.Intent == model.AuthFlowIntentBind || req.Intent == model.AuthFlowIntentVerify {
		identity, ok := middleware.GetSessionAuthIdentity(c)
		if !ok {
			writeAccountStatusError(c, http.StatusUnauthorized, "Sign in to continue")
			return
		}
		if err := service.ValidateAgentDomainForContext(domainCtx, identity.UserID, c.GetInt("role")); err != nil {
			writeAccountStatusError(c, http.StatusForbidden, "Access denied on this agent site")
			return
		}
		userID = identity.UserID
		sessionID = identity.SessionID
		flowPayload.SessionIdentity = &identity

		if req.Intent == model.AuthFlowIntentBind {
			defer func() {
				recordUserSecurityAudit(c, userID, "user.binding_start", map[string]any{
					"provider":   req.Provider,
					"agent_site": true,
					"success":    bindingStarted,
				})
			}()
			ctxBytes, err := common.Marshal(service.AccountBindingContext{Provider: req.Provider})
			if err != nil {
				writeSecurityOperationError(c, err)
				return
			}
			flowPayload.Authorization = middleware.RequireSecurityProof(c, service.VerificationOperation{
				Scope:   service.VerificationScopeAccountBind,
				Context: ctxBytes,
			})
			if flowPayload.Authorization == nil {
				return
			}
		} else {
			verification, err := service.StartOAuthVerification(identity, service.VerificationOperation{
				Scope:   req.Scope,
				Context: req.Context,
			}, req.Provider)
			if err != nil {
				writeSecurityOperationError(c, err)
				return
			}
			flowPayload.Verification = verification
		}
	}

	codeVerifier, codeChallenge, nonce, err := service.GenerateAgentOAuthPKCE()
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	browserNonce, browserNonceHash, err := service.GenerateAgentOAuthBrowserNonce()
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	flowPayload.CodeVerifier = codeVerifier
	flowPayload.Nonce = nonce
	flowPayload.BrowserNonceHash = browserNonceHash

	payloadBytes, err := common.Marshal(flowPayload)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	expiresAt := time.Now().Add(service.AgentOAuthStartTTL)
	state, _, err := model.CreateAuthFlow(model.AuthFlowCreate{
		Purpose:   service.AgentOAuthFlowPurposeStart,
		Provider:  req.Provider,
		Intent:    req.Intent,
		UserId:    userID,
		SessionId: sessionID,
		Payload:   string(payloadBytes),
		ExpiresAt: expiresAt,
	})
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}

	authURL, err := service.BuildAgentOAuthAuthorizationURL(provider, state, codeChallenge, nonce)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	bindingStarted = req.Intent == model.AuthFlowIntentBind
	setAgentOAuthBrowserNonceCookie(c, browserNonce)
	setAuthNoStore(c)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"authorization_url": authURL,
			"state":             state,
			"expires_at":        expiresAt.Unix(),
		},
	})
}

// AgentOAuthCallback handles the upstream OAuth provider redirect on the primary
// domain only (GET /api/agent/oauth/callback/:provider), verifies the flow and
// authoritative agent state from DB, and issues a 60s single-use ticket redirecting
// via pure HTTP 302 to the agent subdomain. For bind and verify intents, /callback
// is strictly read-only; mutations happen only in /exchange after verifying the
// live authenticated session and browser-binding cookie.
func AgentOAuthCallback(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.Header("Referrer-Policy", "no-referrer")

	domainCtx := service.GetAgentDomainContext(c)
	if domainCtx == nil || domainCtx.Kind != service.DomainKindPrimary {
		renderAgentOAuthErrorHTML(c, http.StatusForbidden, "无效回调域名", "Invalid callback host", "该认证回调仅在主域名上可用。", "This OAuth callback is only accepted on the primary domain.")
		return
	}

	providerSlug := strings.TrimSpace(c.Param("provider"))
	state := strings.TrimSpace(c.Query("state"))
	if state == "" {
		renderAgentOAuthErrorHTML(c, http.StatusBadRequest, "授权状态无效", "Invalid authorization state", "缺少状态参数，请返回原站点重新发起登录。", "Missing OAuth state parameter. Please return to your site and try again.")
		return
	}

	// Atomically consume the start flow before any external round trip to enforce
	// single-use CSRF & replay protection.
	flow, err := model.ConsumeAuthFlow(state, model.AuthFlowMatch{
		Purpose:  service.AgentOAuthFlowPurposeStart,
		Provider: providerSlug,
	})
	if err != nil {
		renderAgentOAuthErrorHTML(c, http.StatusBadRequest, "授权链接已失效", "Authorization link expired", "该授权请求已过期、无效或已被使用，请返回原站点重新发起。", "This authorization request is invalid, expired, or has already been used. Please return to your site and try again.")
		return
	}

	var startPayload service.AgentOAuthStartPayload
	if err := common.UnmarshalJsonStr(flow.Payload, &startPayload); err != nil || startPayload.TargetAgentID <= 0 || startPayload.CodeVerifier == "" || startPayload.BrowserNonceHash == "" {
		renderAgentOAuthErrorHTML(c, http.StatusBadRequest, "授权状态异常", "Invalid authorization state", "授权上下文无效，请返回原站点重新发起。", "Invalid authorization context. Please return to your site and try again.")
		return
	}

	// Re-query authoritative agent + ancestor chain directly from DB (Fail-Close).
	targetAgent, chain, dbHost, err := service.ResolveActiveAgentForOAuth(startPayload.TargetAgentID)
	if err != nil || dbHost != startPayload.TargetHost {
		renderAgentOAuthErrorHTML(c, http.StatusForbidden, "站点第三方登录暂不可用", "Third-party login unavailable", "目标代理站点当前已停用或已关闭第三方登录。", "The target agent site is inactive or has disabled third-party login.")
		return
	}

	provider, err := service.LookupEnabledAgentOAuthProvider(providerSlug)
	if err != nil {
		redirectAgentOAuthTicket(c, dbHost, service.AgentOAuthTicketPayload{
			TargetAgentID:    targetAgent.ID,
			TargetHost:       dbHost,
			BrowserNonceHash: startPayload.BrowserNonceHash,
			Intent:           flow.Intent,
			ProviderSlug:     providerSlug,
			ErrorCode:        "OAUTH_PROVIDER_DISABLED",
			ErrorMessage:     "Unknown OAuth provider",
			ErrorStatus:      http.StatusBadRequest,
		})
		return
	}

	// Handle provider-side error cleanly via short-lived error ticket.
	if errCode := strings.TrimSpace(c.Query("error")); errCode != "" {
		msg := "Third-party authorization was cancelled or denied"
		if errCode != "access_denied" {
			msg = "OAuth authorization failed"
		}
		redirectAgentOAuthTicket(c, dbHost, service.AgentOAuthTicketPayload{
			TargetAgentID:    targetAgent.ID,
			TargetHost:       dbHost,
			BrowserNonceHash: startPayload.BrowserNonceHash,
			Intent:           flow.Intent,
			ProviderID:       provider.GetProviderId(),
			ProviderSlug:     providerSlug,
			ProviderName:     provider.GetName(),
			ErrorCode:        "OAUTH_PROVIDER_ERROR",
			ErrorMessage:     msg,
			ErrorStatus:      http.StatusBadRequest,
		})
		return
	}

	code := strings.TrimSpace(c.Query("code"))
	if code == "" {
		redirectAgentOAuthTicket(c, dbHost, service.AgentOAuthTicketPayload{
			TargetAgentID:    targetAgent.ID,
			TargetHost:       dbHost,
			BrowserNonceHash: startPayload.BrowserNonceHash,
			Intent:           flow.Intent,
			ProviderID:       provider.GetProviderId(),
			ProviderSlug:     providerSlug,
			ProviderName:     provider.GetName(),
			ErrorCode:        "OAUTH_INVALID_CODE",
			ErrorMessage:     "Invalid authorization code",
			ErrorStatus:      http.StatusBadRequest,
		})
		return
	}

	callbackURI := service.BuildAgentOAuthCallbackURL(providerSlug)
	token, err := service.ExchangeAgentOAuthToken(c.Request.Context(), provider, code, startPayload.CodeVerifier, callbackURI)
	if err != nil {
		errKey, errParams := extractAgentOAuthErrorMessage(err, "Failed to get token from {{provider}}, please check settings", providerParams(provider.GetName()))
		redirectAgentOAuthTicket(c, dbHost, service.AgentOAuthTicketPayload{
			TargetAgentID:    targetAgent.ID,
			TargetHost:       dbHost,
			BrowserNonceHash: startPayload.BrowserNonceHash,
			Intent:           flow.Intent,
			ProviderID:       provider.GetProviderId(),
			ProviderSlug:     providerSlug,
			ProviderName:     provider.GetName(),
			ErrorCode:        "OAUTH_TOKEN_EXCHANGE_FAILED",
			ErrorMessage:     errKey,
			ErrorParams:      errParams,
			ErrorStatus:      http.StatusBadRequest,
		})
		return
	}

	if err := service.VerifyAgentOAuthIDTokenNonce(token.IDToken, startPayload.Nonce); err != nil {
		redirectAgentOAuthTicket(c, dbHost, service.AgentOAuthTicketPayload{
			TargetAgentID:    targetAgent.ID,
			TargetHost:       dbHost,
			BrowserNonceHash: startPayload.BrowserNonceHash,
			Intent:           flow.Intent,
			ProviderID:       provider.GetProviderId(),
			ProviderSlug:     providerSlug,
			ProviderName:     provider.GetName(),
			ErrorCode:        "OAUTH_NONCE_MISMATCH",
			ErrorMessage:     "OAuth authorization failed",
			ErrorStatus:      http.StatusForbidden,
		})
		return
	}

	oauthUser, err := provider.GetUserInfo(c.Request.Context(), token)
	if err != nil {
		errKey, errParams := extractAgentOAuthErrorMessage(err, "Failed to get user information", nil)
		redirectAgentOAuthTicket(c, dbHost, service.AgentOAuthTicketPayload{
			TargetAgentID:    targetAgent.ID,
			TargetHost:       dbHost,
			BrowserNonceHash: startPayload.BrowserNonceHash,
			Intent:           flow.Intent,
			ProviderID:       provider.GetProviderId(),
			ProviderSlug:     providerSlug,
			ProviderName:     provider.GetName(),
			ErrorCode:        "OAUTH_USERINFO_FAILED",
			ErrorMessage:     errKey,
			ErrorParams:      errParams,
			ErrorStatus:      http.StatusForbidden,
		})
		return
	}

	targetDomainCtx := &service.AgentDomainContext{
		Kind:        service.DomainKindAgent,
		Host:        dbHost,
		Prefix:      targetAgent.SubdomainPrefix,
		AgentID:     targetAgent.ID,
		AgentUserID: targetAgent.UserID,
		Status:      service.ResolveEffectiveAgentStatus(chain),
	}

	switch flow.Intent {
	case model.AuthFlowIntentLogin:
		ticket := handleAgentOAuthCallbackLogin(c, targetAgent, targetDomainCtx, provider, oauthUser, token, startPayload.BrowserNonceHash)
		redirectAgentOAuthTicket(c, dbHost, ticket)
	case model.AuthFlowIntentBind:
		ticket := handleAgentOAuthCallbackBind(targetAgent, targetDomainCtx, provider, oauthUser, flow, &startPayload)
		redirectAgentOAuthTicket(c, dbHost, ticket)
	case model.AuthFlowIntentVerify:
		ticket := handleAgentOAuthCallbackVerify(targetAgent, targetDomainCtx, provider, oauthUser, flow, &startPayload)
		redirectAgentOAuthTicket(c, dbHost, ticket)
	default:
		redirectAgentOAuthTicket(c, dbHost, service.AgentOAuthTicketPayload{
			TargetAgentID:    targetAgent.ID,
			TargetHost:       dbHost,
			BrowserNonceHash: startPayload.BrowserNonceHash,
			Intent:           flow.Intent,
			ProviderID:       provider.GetProviderId(),
			ProviderSlug:     providerSlug,
			ErrorCode:        "OAUTH_INVALID_INTENT",
			ErrorMessage:     "Invalid parameters",
			ErrorStatus:      http.StatusBadRequest,
		})
	}
}

func handleAgentOAuthCallbackLogin(
	c *gin.Context,
	targetAgent *model.Agent,
	targetDomainCtx *service.AgentDomainContext,
	provider *oauth.GenericOAuthProvider,
	oauthUser *oauth.OAuthUser,
	token *oauth.OAuthToken,
	browserNonceHash string,
) service.AgentOAuthTicketPayload {
	baseTicket := service.AgentOAuthTicketPayload{
		TargetAgentID:    targetAgent.ID,
		TargetHost:       targetDomainCtx.Host,
		BrowserNonceHash: browserNonceHash,
		Intent:           model.AuthFlowIntentLogin,
		ProviderID:       provider.GetProviderId(),
		ProviderSlug:     provider.GetConfig().Slug,
		ProviderName:     provider.GetName(),
	}

	// Case A: Existing global 1:1 OAuth binding.
	existingUser, err := model.GetUserByOAuthBinding(provider.GetProviderId(), oauthUser.ProviderUserID)
	if err == nil && existingUser != nil && existingUser.Id > 0 {
		if existingUser.Status != common.UserStatusEnabled {
			baseTicket.ErrorCode = "USER_BANNED"
			baseTicket.ErrorMessage = "User has been banned"
			baseTicket.ErrorStatus = http.StatusForbidden
			return baseTicket
		}
		if err := service.ValidateAgentDomainForContext(targetDomainCtx, existingUser.Id, existingUser.Role); err != nil {
			model.RecordAgentAuditLog(c, model.RecordAgentAuditParams{
				AgentID:       targetAgent.ID,
				ActorUserID:   existingUser.Id,
				ActorUsername: existingUser.Username,
				ActorRole:     "user",
				Action:        "agent.oauth_login_denied",
				TargetType:    "oauth",
				TargetID:      provider.GetConfig().Slug,
				After: map[string]any{
					"reason":          "domain_mismatch",
					"provider":        provider.GetConfig().Slug,
					"target_agent_id": targetAgent.ID,
				},
			})
			baseTicket.ErrorCode = "AGENT_OAUTH_DOMAIN_MISMATCH"
			baseTicket.ErrorMessage = service.ErrAgentOAuthDomainMismatch.Error()
			baseTicket.ErrorStatus = http.StatusForbidden
			return baseTicket
		}
		baseTicket.UserID = existingUser.Id
		baseTicket.AuthVersion = existingUser.AuthVersion
		return baseTicket
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		baseTicket.ErrorCode = "AUTH_INTERNAL_ERROR"
		baseTicket.ErrorMessage = "Please try again later."
		baseTicket.ErrorStatus = http.StatusInternalServerError
		return baseTicket
	}

	// Case B: Brand-new OAuth account -> auto-register as agent sub-user.
	if !common.RegisterEnabled || targetAgent.AllowSelfRegister == 0 {
		baseTicket.ErrorCode = "REGISTRATION_DISABLED"
		baseTicket.ErrorMessage = "New user registration has been disabled by administrator"
		baseTicket.ErrorStatus = http.StatusForbidden
		return baseTicket
	}

	normalizedEmail := model.NormalizeEmail(oauthUser.Email)
	if normalizedEmail != "" {
		if err := service.VerifyAgentOAuthEmailVerified(c.Request.Context(), provider, token); err != nil {
			if errors.Is(err, service.ErrAgentOAuthEmailUnverified) {
				baseTicket.ErrorCode = "OAUTH_EMAIL_UNVERIFIED"
				baseTicket.ErrorMessage = service.ErrAgentOAuthEmailUnverified.Error()
				baseTicket.ErrorStatus = http.StatusForbidden
				return baseTicket
			}
			errKey, errParams := extractAgentOAuthErrorMessage(err, "Failed to get user information", nil)
			baseTicket.ErrorCode = "OAUTH_USERINFO_FAILED"
			baseTicket.ErrorMessage = errKey
			baseTicket.ErrorParams = errParams
			baseTicket.ErrorStatus = http.StatusBadGateway
			return baseTicket
		}
	}

	displayName := strings.TrimSpace(oauthUser.DisplayName)
	if displayName == "" {
		displayName = strings.TrimSpace(oauthUser.Username)
	}
	createdUser, _, _, err := model.CreateAgentOAuthSubUserTx(model.CreateAgentOAuthSubUserParams{
		AgentID:              targetAgent.ID,
		ProviderID:           provider.GetProviderId(),
		ProviderSlug:         provider.GetConfig().Slug,
		ProviderName:         provider.GetName(),
		ProviderUserID:       oauthUser.ProviderUserID,
		DisplayName:          displayName,
		Email:                normalizedEmail,
		PricingTemplateID:    targetAgent.DefaultTemplateID,
		InitialTransferQuota: targetAgent.RegisterWelcomeQuota,
	})
	if err != nil {
		switch {
		case errors.Is(err, model.ErrEmailAlreadyTaken):
			baseTicket.ErrorCode = "EMAIL_ALREADY_TAKEN"
			baseTicket.ErrorMessage = "Email address is already in use"
			baseTicket.ErrorStatus = http.StatusConflict
		case errors.Is(err, model.ErrAgentSelfRegisterDisabled):
			baseTicket.ErrorCode = "REGISTRATION_DISABLED"
			baseTicket.ErrorMessage = "New user registration has been disabled by administrator"
			baseTicket.ErrorStatus = http.StatusForbidden
		case errors.Is(err, model.ErrAgentSubUserLimitExceeded):
			baseTicket.ErrorCode = "AGENT_SUB_USER_LIMIT_EXCEEDED"
			baseTicket.ErrorMessage = "Agent sub-user limit reached"
			baseTicket.ErrorStatus = http.StatusForbidden
		case errors.Is(err, model.ErrExternalIdentityAlreadyClaimed):
			baseTicket.ErrorCode = "ACCOUNT_ALREADY_BOUND"
			baseTicket.ErrorMessage = "This external account is already bound."
			baseTicket.ErrorStatus = http.StatusConflict
		case errors.Is(err, model.ErrAgentInactive):
			baseTicket.ErrorCode = "AGENT_SITE_UNAVAILABLE"
			baseTicket.ErrorMessage = "Agent site is unavailable"
			baseTicket.ErrorStatus = http.StatusForbidden
		default:
			baseTicket.ErrorCode = "OAUTH_REGISTER_FAILED"
			baseTicket.ErrorMessage = "Failed to create account"
			baseTicket.ErrorStatus = http.StatusBadRequest
		}
		return baseTicket
	}

	baseTicket.UserID = createdUser.Id
	baseTicket.AuthVersion = createdUser.AuthVersion
	return baseTicket
}

// handleAgentOAuthCallbackBind is strictly read-only: it validates the initiator
// authorization and provider identity, then defers writing user_oauth_bindings
// until AgentOAuthExchange verifies the live browser session and nonce cookie.
func handleAgentOAuthCallbackBind(
	targetAgent *model.Agent,
	targetDomainCtx *service.AgentDomainContext,
	provider *oauth.GenericOAuthProvider,
	oauthUser *oauth.OAuthUser,
	flow *model.AuthFlow,
	startPayload *service.AgentOAuthStartPayload,
) service.AgentOAuthTicketPayload {
	providerSlug := provider.GetConfig().Slug
	ticket := service.AgentOAuthTicketPayload{
		TargetAgentID:    targetAgent.ID,
		TargetHost:       targetDomainCtx.Host,
		BrowserNonceHash: startPayload.BrowserNonceHash,
		Intent:           model.AuthFlowIntentBind,
		ProviderID:       provider.GetProviderId(),
		ProviderSlug:     providerSlug,
		ProviderName:     provider.GetName(),
	}
	if startPayload.SessionIdentity == nil || startPayload.Authorization == nil || flow.UserId != startPayload.SessionIdentity.UserID {
		ticket.ErrorCode = "AUTH_FLOW_INVALID"
		ticket.ErrorMessage = "Verification flow expired"
		ticket.ErrorStatus = http.StatusForbidden
		return ticket
	}
	identity := *startPayload.SessionIdentity
	ticket.UserID = identity.UserID
	ticket.SessionID = identity.SessionID
	ticket.AuthVersion = identity.UserAuthVersion

	ctxBytes, err := common.Marshal(service.AccountBindingContext{Provider: providerSlug})
	if err != nil {
		ticket.ErrorCode = "AUTH_INTERNAL_ERROR"
		ticket.ErrorMessage = "Please try again later."
		ticket.ErrorStatus = http.StatusInternalServerError
		return ticket
	}
	if err := service.ValidateFlowAuthorization(identity, service.VerificationOperation{
		Scope:   service.VerificationScopeAccountBind,
		Context: ctxBytes,
	}, startPayload.Authorization); err != nil {
		ticket.ErrorCode = "AUTH_FLOW_INVALID"
		ticket.ErrorMessage = "Verification flow expired"
		ticket.ErrorStatus = http.StatusForbidden
		return ticket
	}

	user, err := model.GetUserById(identity.UserID, false)
	if err != nil || user == nil || user.Status != common.UserStatusEnabled || user.AuthVersion != identity.UserAuthVersion {
		ticket.ErrorCode = "AUTH_TOKEN_INVALID"
		ticket.ErrorMessage = "Sign in to continue"
		ticket.ErrorStatus = http.StatusUnauthorized
		return ticket
	}
	if err := service.ValidateAgentDomainForContext(targetDomainCtx, user.Id, user.Role); err != nil {
		ticket.ErrorCode = "AGENT_OAUTH_DOMAIN_MISMATCH"
		ticket.ErrorMessage = "Access denied on this agent site"
		ticket.ErrorStatus = http.StatusForbidden
		return ticket
	}

	ticket.Authorization = startPayload.Authorization
	ticket.VerifiedProviderUserID = oauthUser.ProviderUserID
	return ticket
}

func handleAgentOAuthCallbackVerify(
	targetAgent *model.Agent,
	targetDomainCtx *service.AgentDomainContext,
	provider *oauth.GenericOAuthProvider,
	oauthUser *oauth.OAuthUser,
	flow *model.AuthFlow,
	startPayload *service.AgentOAuthStartPayload,
) service.AgentOAuthTicketPayload {
	providerSlug := provider.GetConfig().Slug
	ticket := service.AgentOAuthTicketPayload{
		TargetAgentID:    targetAgent.ID,
		TargetHost:       targetDomainCtx.Host,
		BrowserNonceHash: startPayload.BrowserNonceHash,
		Intent:           model.AuthFlowIntentVerify,
		ProviderID:       provider.GetProviderId(),
		ProviderSlug:     providerSlug,
		ProviderName:     provider.GetName(),
	}
	if startPayload.SessionIdentity == nil || startPayload.Verification == nil || flow.UserId != startPayload.SessionIdentity.UserID {
		ticket.ErrorCode = "AUTH_FLOW_INVALID"
		ticket.ErrorMessage = "Verification flow expired"
		ticket.ErrorStatus = http.StatusForbidden
		return ticket
	}
	identity := *startPayload.SessionIdentity
	ticket.UserID = identity.UserID
	ticket.SessionID = identity.SessionID
	ticket.AuthVersion = identity.UserAuthVersion

	user, err := model.GetUserById(identity.UserID, false)
	if err != nil || user == nil || user.Status != common.UserStatusEnabled || user.AuthVersion != identity.UserAuthVersion {
		ticket.ErrorCode = "AUTH_TOKEN_INVALID"
		ticket.ErrorMessage = "Sign in to continue"
		ticket.ErrorStatus = http.StatusUnauthorized
		return ticket
	}
	if err := service.ValidateAgentDomainForContext(targetDomainCtx, user.Id, user.Role); err != nil {
		ticket.ErrorCode = "AGENT_OAUTH_DOMAIN_MISMATCH"
		ticket.ErrorMessage = "Access denied on this agent site"
		ticket.ErrorStatus = http.StatusForbidden
		return ticket
	}

	expectedUserID, err := service.GetOAuthVerificationBinding(identity, startPayload.Verification.Scope, providerSlug)
	if err != nil {
		ticket.ErrorCode = "SECURITY_METHOD_UNAVAILABLE"
		ticket.ErrorMessage = service.ErrVerificationUnavailable.Error()
		ticket.ErrorStatus = http.StatusForbidden
		return ticket
	}
	if oauthUser.ProviderUserID == "" || oauthUser.ProviderUserID != expectedUserID || oauthUser.ProviderUserID != startPayload.Verification.ProviderUserID {
		ticket.ErrorCode = "OAUTH_ACCOUNT_MISMATCH"
		ticket.ErrorMessage = service.ErrOAuthAccountMismatch.Error()
		ticket.ErrorStatus = http.StatusForbidden
		return ticket
	}

	ticket.Verification = startPayload.Verification
	ticket.VerifiedProviderUserID = oauthUser.ProviderUserID
	return ticket
}

// AgentOAuthExchange consumes a 60s single-use broker ticket on the exact target
// agent subdomain (POST /api/agent/oauth/exchange, guarded by SessionCookieOriginGuard
// and the host-only HttpOnly browser-binding nonce cookie).
func AgentOAuthExchange(c *gin.Context) {
	setAuthNoStore(c)
	// Read the browser-binding nonce cookie and immediately queue its deletion
	// before any response headers are flushed.
	browserNonce, cookieErr := c.Cookie(service.AgentOAuthBrowserNonceCookie)
	clearAgentOAuthBrowserNonceCookie(c)

	if !agent_setting.IsEnabled() || !agent_setting.OAuthEnabled() {
		writeAccountStatusError(c, http.StatusForbidden, "Third-party login is disabled on this site")
		return
	}
	domainCtx := service.GetAgentDomainContext(c)
	if domainCtx == nil || domainCtx.Kind != service.DomainKindAgent || domainCtx.Snapshot == nil {
		writeAccountStatusError(c, http.StatusForbidden, "Agent subdomain OAuth is only available on agent sites")
		return
	}

	var req agentOAuthExchangeRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	req.Ticket = strings.TrimSpace(req.Ticket)
	if req.Ticket == "" {
		writeAccountStatusError(c, http.StatusBadRequest, "Invalid or expired authorization ticket")
		return
	}

	// Atomically consume the ticket first so even a misdirected or stolen ticket
	// is immediately burned and cannot be replayed or probed.
	flow, err := model.ConsumeAuthFlow(req.Ticket, model.AuthFlowMatch{
		Purpose: service.AgentOAuthFlowPurposeTicket,
	})
	if err != nil {
		writeAccountStatusError(c, http.StatusForbidden, "Invalid or expired authorization ticket")
		return
	}

	var ticket service.AgentOAuthTicketPayload
	if err := common.UnmarshalJsonStr(flow.Payload, &ticket); err != nil {
		writeAccountStatusError(c, http.StatusForbidden, "Invalid or expired authorization ticket")
		return
	}

	// Strictly bind ticket to the exact target agent ID and host.
	if ticket.TargetAgentID != domainCtx.AgentID || !strings.EqualFold(ticket.TargetHost, domainCtx.Host) {
		writeAccountStatusError(c, http.StatusForbidden, "Authorization ticket does not match this site")
		return
	}

	// Strictly bind ticket to the browser that initiated /start (prevents OAuth Login/Bind CSRF).
	if cookieErr != nil || browserNonce == "" || ticket.BrowserNonceHash == "" {
		writeAccountStatusError(c, http.StatusForbidden, "Invalid or expired authorization ticket")
		return
	}
	gotHash := service.HashAgentOAuthBrowserNonce(browserNonce)
	if subtle.ConstantTimeCompare([]byte(gotHash), []byte(ticket.BrowserNonceHash)) != 1 {
		writeAccountStatusError(c, http.StatusForbidden, "Invalid or expired authorization ticket")
		return
	}

	// Fail-Close if the target agent was disabled or turned off OAuth mid-flight.
	if _, _, dbHost, err := service.ResolveActiveAgentForOAuth(domainCtx.AgentID); err != nil || !strings.EqualFold(dbHost, domainCtx.Host) {
		writeAccountStatusError(c, http.StatusForbidden, "Third-party login is disabled on this site")
		return
	}

	if ticket.ErrorMessage != "" {
		status := ticket.ErrorStatus
		if status < 400 || status >= 600 {
			status = http.StatusBadRequest
		}
		extra := gin.H{}
		if ticket.ErrorCode != "" {
			extra["code"] = ticket.ErrorCode
		}
		var msg *common.Message
		if len(ticket.ErrorParams) > 0 {
			msg = common.NewMessage(ticket.ErrorMessage, ticket.ErrorParams)
		} else {
			msg = common.NewMessage(ticket.ErrorMessage)
		}
		common.ApiErrorStatus(c, status, msg, extra)
		return
	}

	switch ticket.Intent {
	case model.AuthFlowIntentLogin:
		user, err := model.GetUserById(ticket.UserID, false)
		if err != nil || user == nil || user.Id <= 0 || user.Status != common.UserStatusEnabled {
			writeAccountStatusError(c, http.StatusForbidden, "User has been banned")
			return
		}
		if ticket.AuthVersion <= 0 || user.AuthVersion != ticket.AuthVersion {
			writeAccountStatusError(c, http.StatusForbidden, "Invalid or expired authorization ticket")
			return
		}
		if err := service.ValidateAgentDomainLogin(c, user); err != nil {
			writeAccountStatusError(c, http.StatusForbidden, service.ErrAgentOAuthDomainMismatch.Error())
			return
		}
		c.Set("login_method", "oauth:"+ticket.ProviderSlug)
		setupLogin(user, nil, c)

	case model.AuthFlowIntentBind:
		identity, ok := middleware.GetSessionAuthIdentity(c)
		if !ok || identity.UserID != ticket.UserID || identity.SessionID != ticket.SessionID || ticket.AuthVersion <= 0 || identity.UserAuthVersion != ticket.AuthVersion {
			writeAccountStatusError(c, http.StatusForbidden, "Invalid or expired authorization ticket")
			return
		}
		bindSucceeded, notificationFailed := false, false
		defer func() {
			recordUserSecurityAudit(c, identity.UserID, "user.binding_bind", map[string]any{
				"provider":            ticket.ProviderSlug,
				"agent_site":          true,
				"target_agent_id":     domainCtx.AgentID,
				"success":             bindSucceeded,
				"notification_failed": notificationFailed,
			})
		}()
		ctxBytes, err := common.Marshal(service.AccountBindingContext{Provider: ticket.ProviderSlug})
		if err != nil {
			writeSecurityOperationError(c, err)
			return
		}
		if err := service.ValidateFlowAuthorization(identity, service.VerificationOperation{
			Scope:   service.VerificationScopeAccountBind,
			Context: ctxBytes,
		}, ticket.Authorization); err != nil {
			writeSecurityOperationError(c, err)
			return
		}
		if err := service.BindAgentOAuthAccountTx(identity, ticket.ProviderID, ticket.VerifiedProviderUserID); err != nil {
			switch {
			case errors.Is(err, model.ErrExternalIdentityAlreadyClaimed):
				common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("This external account is already bound."), gin.H{"code": "ACCOUNT_ALREADY_BOUND"})
			case errors.Is(err, service.ErrAgentOAuthAlreadyBoundSelf):
				common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage(service.ErrAgentOAuthAlreadyBoundSelf.Error()), gin.H{"code": "ACCOUNT_ALREADY_BOUND"})
			default:
				writeSecurityOperationError(c, err)
			}
			return
		}
		bindSucceeded = true
		user, err := model.GetUserById(identity.UserID, false)
		if err != nil {
			notificationFailed = true
		} else {
			providerName := ticket.ProviderName
			if providerName == "" {
				providerName = ticket.ProviderSlug
			}
			notificationFailed = service.NotifyAccountSecurityChange(
				service.AccountMailLanguage(c, user.Id),
				user.Email,
				i18n.MsgSecurityEventLoginLinked,
				map[string]any{"Provider": providerName},
			) != nil
		}
		common.ApiSuccessT(c, "Binding successful", gin.H{
			"intent":               model.AuthFlowIntentBind,
			"provider":             ticket.ProviderSlug,
			"bound":                true,
			"notification_warning": notificationFailed,
		})

	case model.AuthFlowIntentVerify:
		identity, ok := middleware.GetSessionAuthIdentity(c)
		if !ok || identity.UserID != ticket.UserID || identity.SessionID != ticket.SessionID || ticket.AuthVersion <= 0 || identity.UserAuthVersion != ticket.AuthVersion {
			writeAccountStatusError(c, http.StatusForbidden, "Invalid or expired authorization ticket")
			return
		}
		proof, err := service.FinishOAuthVerification(identity, ticket.ProviderSlug, ticket.VerifiedProviderUserID, ticket.Verification)
		if err != nil {
			writeSecurityOperationError(c, err)
			return
		}
		recordUserSecurityAudit(c, identity.UserID, "user.security_verify", map[string]any{
			"method":     proof.Method,
			"scope":      proof.Scope,
			"provider":   ticket.ProviderSlug,
			"agent_site": true,
		})
		common.ApiSuccess(c, gin.H{
			"intent":   model.AuthFlowIntentVerify,
			"provider": ticket.ProviderSlug,
			"proof":    proof,
		})

	default:
		writeAccountStatusError(c, http.StatusBadRequest, "Invalid parameters")
	}
}

func redirectAgentOAuthTicket(c *gin.Context, dbHost string, ticket service.AgentOAuthTicketPayload) {
	payloadBytes, err := common.Marshal(ticket)
	if err != nil {
		renderAgentOAuthErrorHTML(c, http.StatusInternalServerError, "授权处理失败", "Authorization failed", "服务暂时不可用，请稍后重试。", "Service temporarily unavailable. Please try again later.")
		return
	}
	opaqueTicket, _, err := model.CreateAuthFlow(model.AuthFlowCreate{
		Purpose:   service.AgentOAuthFlowPurposeTicket,
		Provider:  ticket.ProviderSlug,
		Intent:    ticket.Intent,
		UserId:    ticket.UserID,
		SessionId: ticket.SessionID,
		Payload:   string(payloadBytes),
		ExpiresAt: time.Now().Add(service.AgentOAuthTicketTTL),
	})
	if err != nil {
		renderAgentOAuthErrorHTML(c, http.StatusInternalServerError, "授权处理失败", "Authorization failed", "无法签发登录票据，请稍后重试。", "Unable to issue login ticket. Please try again later.")
		return
	}
	target := service.BuildAgentOAuthCallbackRedirectURL(dbHost, opaqueTicket)
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.Header("Referrer-Policy", "no-referrer")
	c.Redirect(http.StatusFound, target)
}

func extractAgentOAuthErrorMessage(err error, fallbackKey string, fallbackParams map[string]any) (string, map[string]any) {
	switch e := err.(type) {
	case *oauth.AccessDeniedError:
		if strings.TrimSpace(e.Message) != "" {
			return e.Message, nil
		}
	case *oauth.OAuthError:
		if e.Message != nil && strings.TrimSpace(e.Message.Key) != "" {
			return e.Message.Key, e.Message.Params
		}
	}
	return fallbackKey, fallbackParams
}

func renderAgentOAuthErrorHTML(c *gin.Context, status int, titleZH, titleEN, bodyZH, bodyEN string) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	page := `<!doctype html>
<html lang="zh-CN">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>` +
		strconv.Itoa(status) + ` - ` + html.EscapeString(titleZH) + ` / ` + html.EscapeString(titleEN) + `</title></head>
<body style="font-family:system-ui,-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,'PingFang SC','Microsoft YaHei',sans-serif;display:flex;align-items:center;justify-content:center;min-height:100vh;margin:0;background:#f8fafc;color:#0f172a">
<div style="text-align:center;max-width:460px;padding:32px 24px">
<h1 style="margin:0 0 8px;font-size:28px;font-weight:700">` + strconv.Itoa(status) + `</h1>
<p style="margin:0 0 14px;font-size:16px;font-weight:600;color:#1e293b">` + html.EscapeString(titleZH) + ` · ` + html.EscapeString(titleEN) + `</p>
<p style="margin:0 0 10px;font-size:14px;line-height:1.6;color:#475569">` + html.EscapeString(bodyZH) + `</p>
<p style="margin:0;font-size:13px;line-height:1.6;color:#64748b">` + html.EscapeString(bodyEN) + `</p>
</div>
</body>
</html>`
	c.Data(status, "text/html; charset=utf-8", []byte(page))
}
