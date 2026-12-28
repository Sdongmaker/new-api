package service

import (
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/gin-gonic/gin"
)

const (
	// AgentLoginErrorMessage matches the upstream invalid credentials message
	// byte-for-byte to prevent account and tenant enumeration (OWASP ASVS §2.2.2).
	AgentLoginErrorMessage = "Username or password is incorrect, or user has been banned"
)

var (
	ErrAgentDomainLoginDenied = errors.New("domain login denied")
)

// ValidateAgentDomainLogin enforces the 4-role x 3-domain login isolation matrix.
func ValidateAgentDomainLogin(c *gin.Context, user *model.User) error {
	if !agent_setting.IsEnabled() || user == nil {
		return nil
	}
	return ValidateAgentDomainForContext(GetAgentDomainContext(c), user.Id, user.Role)
}

// ValidateAgentDomainAccess enforces the same isolation matrix for authenticated
// dashboard requests (JWT, PAT, Refresh, 2FA/Passkey completion).
func ValidateAgentDomainAccess(c *gin.Context, userID int, userRole int) error {
	if !agent_setting.IsEnabled() || userID <= 0 {
		return nil
	}
	return ValidateAgentDomainForContext(GetAgentDomainContext(c), userID, userRole)
}

// ValidateAgentDomainForContext evaluates the isolation matrix using an immutable
// AgentDomainContext snapshot (safe to call from background email workers).
func ValidateAgentDomainForContext(domainCtx *AgentDomainContext, userID int, userRole int) error {
	if !agent_setting.IsEnabled() || userID <= 0 {
		return nil
	}
	if domainCtx == nil {
		domainCtx = &AgentDomainContext{Kind: DomainKindPrimary}
	}
	if domainCtx.Kind == DomainKindUnavailable || domainCtx.Kind == DomainKindUnknown {
		return ErrAgentDomainLoginDenied
	}

	// Root & Admin users may only access the primary domain.
	if userRole >= common.RoleAdminUser {
		if domainCtx.Kind == DomainKindPrimary {
			return nil
		}
		return ErrAgentDomainLoginDenied
	}

	// Check if user is an agent owner.
	if agent, err := model.GetAgentByUserID(userID); err == nil && agent != nil {
		chain, chainErr := model.GetAgentAncestorChain(model.DB, agent.ID)
		if chainErr != nil {
			return chainErr
		}
		effStatus := ResolveEffectiveAgentStatus(chain)
		if effStatus == model.AgentStatusDisabled {
			return ErrAgentDomainLoginDenied
		}
		if agent.EffectiveLevel() == 1 {
			if domainCtx.Kind == DomainKindPrimary {
				// L1 owner can log in on primary site (even if suspended, for read-only reconciliation).
				return nil
			}
			if domainCtx.Kind == DomainKindAgent && domainCtx.AgentID == agent.ID && effStatus == model.AgentStatusActive {
				// L1 owner can log in on their own active subdomain, never on another agent's subdomain.
				return nil
			}
			return ErrAgentDomainLoginDenied
		}
		// L2 / L3 owner: forbidden on primary domain; allowed ONLY on own active subdomain
		// OR direct parent's active subdomain (supports read-only console when self is suspended).
		if domainCtx.Kind != DomainKindAgent {
			return ErrAgentDomainLoginDenied
		}
		if domainCtx.AgentID == agent.ID && effStatus == model.AgentStatusActive {
			return nil
		}
		if agent.ParentAgentID > 0 && domainCtx.AgentID == agent.ParentAgentID && domainCtx.Status == model.AgentStatusActive {
			return nil
		}
		return ErrAgentDomainLoginDenied
	} else if err != nil && !errors.Is(err, model.ErrAgentNotFound) {
		return err
	}

	// Check if user is an agent sub-user.
	if sub, err := model.GetAgentSubUserByUserID(userID); err == nil && sub != nil {
		// Sub-users are strictly forbidden on primary domain and other agents' subdomains.
		if domainCtx.Kind != DomainKindAgent {
			return ErrAgentDomainLoginDenied
		}
		if sub.AgentID != domainCtx.AgentID || sub.Status != model.AgentSubUserStatusActive || domainCtx.Status != model.AgentStatusActive {
			return ErrAgentDomainLoginDenied
		}
		chain, chainErr := model.GetAgentAncestorChain(model.DB, sub.AgentID)
		if chainErr != nil {
			return chainErr
		}
		if ResolveEffectiveAgentStatus(chain) != model.AgentStatusActive {
			return ErrAgentDomainLoginDenied
		}
		return nil
	} else if err != nil && !errors.Is(err, model.ErrAgentSubUserNotFound) {
		return err
	}

	// Direct platform customer: only allowed on primary domain.
	if domainCtx.Kind == DomainKindPrimary {
		return nil
	}
	return ErrAgentDomainLoginDenied
}

// BuildSelfAgentInfo returns read-only agent metadata attached to /api/user/self,
// login, and refresh responses.
func BuildSelfAgentInfo(userID int) map[string]any {
	info := map[string]any{
		"is_agent":    false,
		"is_sub_user": false,
	}
	if !agent_setting.IsEnabled() || userID <= 0 || model.DB == nil {
		return info
	}
	if agent, err := model.GetAgentByUserID(userID); err == nil && agent != nil {
		info["is_agent"] = true
		info["agent_id"] = agent.ID
		info["agent_code"] = agent.Code
		info["agent_status"] = agent.Status
		info["level"] = agent.EffectiveLevel()
		info["parent_agent_id"] = agent.ParentAgentID
		info["root_agent_id"] = agent.EffectiveRootAgentID()
		info["subdomain_prefix"] = agent.SubdomainPrefix
		info["subdomain_url"] = "https://" + agent.SubdomainPrefix + "." + agent_setting.RootDomain()
		info["max_sub_agents"] = agent.MaxSubAgents
		info["allow_sub_online_topup"] = agent.AllowsSubOnlineTopUp()
		info["allow_self_online_topup"] = agent.AllowsSelfOnlineTopUp()

		chain, chainErr := model.GetAgentAncestorChain(model.DB, agent.ID)
		if chainErr != nil || len(chain) == 0 {
			// P2-2: Fail-Close UI metadata on ancestor lookup error instead of degrading to active/enabled.
			info["parent_prefix"] = ""
			info["allow_create_sub_agent"] = false
			info["effective_status"] = model.AgentStatusSuspended
			info["effective_allow_sub_online_topup"] = false
			info["effective_allow_self_online_topup"] = false
			return info
		}
		snap := agentToDomainSnapshot(agent, chain)
		info["parent_prefix"] = snap.ParentPrefix
		info["allow_create_sub_agent"] = agent.AllowCreateSubAgent != 0 && agent.EffectiveLevel() < model.AgentMaxLevel && snap.EffectiveStatus == model.AgentStatusActive
		info["effective_status"] = snap.EffectiveStatus
		info["effective_allow_sub_online_topup"] = snap.EffectiveAllowSubOnlineTopUp
		info["effective_allow_self_online_topup"] = snap.EffectiveAllowSelfOnlineTopUp
		return info
	}
	if sub, err := model.GetAgentSubUserByUserID(userID); err == nil && sub != nil {
		info["is_sub_user"] = true
		info["sub_user_agent_id"] = sub.AgentID
		info["sub_user_status"] = sub.Status
		info["daily_quota_limit"] = sub.DailyQuotaLimit
		info["total_quota_limit"] = sub.TotalQuotaLimit
		if chain, err := model.GetAgentAncestorChain(model.DB, sub.AgentID); err == nil && len(chain) > 0 {
			agent := chain[len(chain)-1]
			snap := agentToDomainSnapshot(agent, chain)
			info["agent_brand_name"] = agent.BrandName
			info["agent_contact_info"] = agent.ContactInfo
			info["agent_subdomain_prefix"] = agent.SubdomainPrefix
			info["agent_subdomain_url"] = "https://" + agent.SubdomainPrefix + "." + agent_setting.RootDomain()
			info["enforce_api_host_isolation"] = snap.EffectiveEnforceAPIHostIsolation
			info["allow_sub_online_topup"] = snap.EffectiveAllowSubOnlineTopUp
			info["effective_allow_sub_online_topup"] = snap.EffectiveAllowSubOnlineTopUp
		} else {
			info["allow_sub_online_topup"] = false
			info["effective_allow_sub_online_topup"] = false
		}
	}
	return info
}

// ApplyAgentStatusOverrides applies subdomain whitelabeling and disables OAuth/Passkey
// login switches on agent subdomains for /api/status.
func ApplyAgentStatusOverrides(c *gin.Context, data gin.H) {
	if !agent_setting.IsEnabled() || data == nil {
		return
	}
	domainCtx := GetAgentDomainContext(c)
	if domainCtx == nil || domainCtx.Kind != DomainKindAgent || domainCtx.Snapshot == nil {
		return
	}
	snap := domainCtx.Snapshot
	if snap.BrandName != "" {
		data["system_name"] = snap.BrandName
	} else if snap.Name != "" {
		data["system_name"] = snap.Name
	}
	// Always override logo so an empty agent logo falls back to DEFAULT_LOGO on the frontend
	// rather than leaking the primary platform's custom logo URL.
	data["logo"] = snap.LogoURL
	safeFooter := ""
	if snap.FooterHTML != "" {
		if sanitized, err := SanitizeAgentFooterHTML(snap.FooterHTML); err == nil {
			safeFooter = sanitized
		}
	}
	subdomainURL := "https://" + snap.Prefix + "." + agent_setting.RootDomain()
	data["server_address"] = subdomainURL
	regEnabled, _ := data["register_enabled"].(bool)
	data["register_enabled"] = regEnabled && snap.AllowSelfRegister
	// Disable third-party OAuth, Passkey, and companion primary metadata on agent subdomains.
	data["github_oauth"] = false
	data["github_client_id"] = ""
	data["discord_oauth"] = false
	data["discord_client_id"] = ""
	data["linuxdo_oauth"] = false
	data["linuxdo_client_id"] = ""
	data["telegram_oauth"] = false
	data["telegram_oauth_configured"] = false
	data["telegram_bot_name"] = ""
	data["wechat_login"] = false
	data["oidc_enabled"] = false
	data["oidc_client_id"] = ""
	data["oidc_authorization_endpoint"] = ""
	data["oidc_display_name"] = ""
	data["passkey_login"] = false
	data["passkey_display_name"] = ""
	data["passkey_rp_id"] = ""
	data["passkey_rp_ids"] = []string{}
	data["checkin_enabled"] = false
	data["demo_site_enabled"] = false
	allowAgentOAuth := agent_setting.OAuthEnabled() && snap.PortalConfig.EffectiveAllowOAuthLogin()
	data["agent_oauth_enabled"] = allowAgentOAuth
	if !allowAgentOAuth {
		delete(data, "custom_oauth_providers")
	}
	applyAgentPortalStatusOverrides(c, data, snap, subdomainURL, safeFooter)
}

// ResolveEmailBrandAndBaseURL resolves the display brand name and base URL for
// verification and password-reset emails based on the request domain snapshot.
func ResolveEmailBrandAndBaseURL(domainCtx *AgentDomainContext, defaultSystemName, defaultServerAddress string) (string, string) {
	if !agent_setting.IsEnabled() || domainCtx == nil || domainCtx.Kind != DomainKindAgent || domainCtx.Snapshot == nil {
		return defaultSystemName, defaultServerAddress
	}
	brand := domainCtx.Snapshot.BrandName
	if brand == "" {
		brand = defaultSystemName
	}
	baseURL := "https://" + domainCtx.Snapshot.Prefix + "." + agent_setting.RootDomain()
	return brand, baseURL
}

// SelfRegisterAgentSubUser atomically registers a new sub-user under the
// subdomain's authoritative agent with strictly zero platform signup bonus.
func SelfRegisterAgentSubUser(c *gin.Context, domainCtx *AgentDomainContext, username, password, verifiedEmail string) (*model.User, *model.AgentSubUser, error) {
	if domainCtx == nil || domainCtx.Kind != DomainKindAgent || domainCtx.Snapshot == nil {
		return nil, nil, ErrAgentDomainLoginDenied
	}
	if !domainCtx.Snapshot.AllowSelfRegister {
		return nil, nil, common.NewMessage("New user registration has been disabled by administrator")
	}
	user, sub, _, err := model.CreateAgentSubUserTx(model.CreateAgentSubUserParams{
		AgentID:              domainCtx.AgentID,
		Username:             username,
		DisplayName:          username,
		Password:             password,
		Email:                verifiedEmail,
		Source:               model.AgentSubUserSourceSelfRegister,
		PricingTemplateID:    domainCtx.Snapshot.DefaultTemplateID,
		InitialTransferQuota: domainCtx.Snapshot.RegisterWelcomeQuota,
		TransferLedgerType:   model.AgentLedgerTypeRegisterBonus,
		AllowZeroIfLowFund:   true,
		IdempotencyKey:       fmt.Sprintf("self_reg:%d:%s", domainCtx.AgentID, username),
		OperatorUserID:       0,
		OperatorRole:         "system",
		Remark:               "Self-registered on agent subdomain",
	})
	return user, sub, err
}
