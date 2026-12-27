package middleware

import (
	"errors"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/gin-gonic/gin"
)

const agentContextKey = "agent_entity"

// AgentAuth verifies that the authenticated user is an agent owner. When
// allowSuspendedRead is true, suspended agents may still inspect overview and
// reconciliation endpoints; all write routes pass allowSuspendedRead=false.
func AgentAuth(allowSuspendedRead bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !agent_setting.IsEnabled() {
			abortWithWebMessage(c, http.StatusForbidden, "AGENT_FEATURE_DISABLED", common.NewMessage("Agent feature is disabled"))
			return
		}
		userID := c.GetInt("id")
		if userID <= 0 {
			abortWithWebMessage(c, http.StatusUnauthorized, "AUTH_REQUIRED", common.NewMessage("Unauthorized"))
			return
		}
		agent, err := model.GetAgentByUserID(userID)
		if err != nil {
			if errors.Is(err, model.ErrAgentNotFound) {
				abortWithWebMessage(c, http.StatusForbidden, "AGENT_ACCESS_DENIED", common.NewMessage("Agent privileges required"))
				return
			}
			abortWithWebMessage(c, http.StatusInternalServerError, "AGENT_LOOKUP_FAILED", common.NewMessage("Database error, please contact the administrator"))
			return
		}
		chain, chainErr := model.GetAgentAncestorChain(model.DB, agent.ID)
		if chainErr != nil {
			abortWithWebMessage(c, http.StatusInternalServerError, "AGENT_LOOKUP_FAILED", common.NewMessage("Database error, please contact the administrator"))
			return
		}
		effStatus := service.ResolveEffectiveAgentStatus(chain)
		if effStatus == model.AgentStatusDisabled {
			abortWithWebMessage(c, http.StatusForbidden, "AGENT_DISABLED", common.NewMessage("Agent account has been disabled"))
			return
		}
		if effStatus == model.AgentStatusSuspended && !allowSuspendedRead {
			abortWithWebMessage(c, http.StatusForbidden, "AGENT_SUSPENDED", common.NewMessage("Agent account is suspended"))
			return
		}
		c.Set(agentContextKey, agent)
		c.Set("agent_id", agent.ID)
		c.Set("agent_effective_status", effStatus)
		c.Next()
	}
}

func GetAgentFromContext(c *gin.Context) (*model.Agent, bool) {
	if c == nil {
		return nil, false
	}
	v, ok := c.Get(agentContextKey)
	if !ok {
		return nil, false
	}
	agent, ok := v.(*model.Agent)
	return agent, ok && agent != nil
}

// RejectAgentOrSubUserPlatformFunding blocks BOTH agents and agent sub-users
// from platform-direct top-up, online payments, subscription purchases, affiliate
// transfer, and daily check-in so the closed prepaid reconciliation identity holds
// unconditionally (P0-5).
func RejectAgentOrSubUserPlatformFunding() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !agent_setting.IsEnabled() {
			c.Next()
			return
		}
		userID := c.GetInt("id")
		if userID <= 0 {
			c.Next()
			return
		}
		isAgent, isSubUser, err := model.IsUserAgentOrSubUser(userID)
		if err != nil {
			abortWithWebMessage(c, http.StatusServiceUnavailable, "AGENT_LOOKUP_FAILED", common.NewMessage("Database error, please contact the administrator"))
			return
		}
		if isAgent || isSubUser {
			abortWithWebMessage(c, http.StatusForbidden, "AGENT_PLATFORM_FUNDING_DISABLED", common.NewMessage("This feature is managed by your agent. Please contact your agent for top-up."))
			return
		}
		c.Next()
	}
}

// RejectAgentSubUserPlatformFunding is kept as a compatibility alias to
// RejectAgentOrSubUserPlatformFunding.
func RejectAgentSubUserPlatformFunding() gin.HandlerFunc {
	return RejectAgentOrSubUserPlatformFunding()
}

// AllowAgentOrSubUserOnlineTopUp gates online payment quoting and initiation
// routes for agents and agent sub-users:
//   - Active agent: allowed on primary domain OR own active subdomain.
//   - Active sub-user: allowed ONLY on own active agent's subdomain when the
//     agent is active and AllowSubOnlineTopUp is enabled (DisableSubOnlineTopUp == 0).
//   - Direct platform users: always passed through.
func AllowAgentOrSubUserOnlineTopUp() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !agent_setting.IsEnabled() {
			c.Next()
			return
		}
		userID := c.GetInt("id")
		if userID <= 0 {
			c.Next()
			return
		}

		// 1. Agent owner self online top-up
		agent, err := model.GetAgentByUserID(userID)
		if err != nil && !errors.Is(err, model.ErrAgentNotFound) {
			abortWithWebMessage(c, http.StatusServiceUnavailable, "AGENT_LOOKUP_FAILED", common.NewMessage("Database error, please contact the administrator"))
			return
		}
		if agent != nil {
			chain, chainErr := model.GetAgentAncestorChain(model.DB, agent.ID)
			if chainErr != nil {
				abortWithWebMessage(c, http.StatusServiceUnavailable, "AGENT_LOOKUP_FAILED", common.NewMessage("Database error, please contact the administrator"))
				return
			}
			effStatus := service.ResolveEffectiveAgentStatus(chain)
			if effStatus != model.AgentStatusActive {
				abortWithWebMessage(c, http.StatusForbidden, "AGENT_ONLINE_TOPUP_DISABLED", common.NewMessage("Online top-up is not available for inactive agent accounts."))
				return
			}
			if !agent.AllowsSelfOnlineTopUp() {
				abortWithWebMessage(c, http.StatusForbidden, "AGENT_ONLINE_TOPUP_DISABLED", common.NewMessage("Online self top-up is not enabled for this agent account."))
				return
			}
			domainCtx := service.GetAgentDomainContext(c)
			onPrimary := domainCtx != nil && domainCtx.Kind == service.DomainKindPrimary
			onOwnSubdomain := domainCtx != nil && domainCtx.Kind == service.DomainKindAgent && domainCtx.AgentID == agent.ID
			if agent.EffectiveLevel() == 1 {
				if !onPrimary && !onOwnSubdomain {
					abortWithWebMessage(c, http.StatusForbidden, "AGENT_ONLINE_TOPUP_DISABLED", common.NewMessage("Online top-up is not allowed on this domain."))
					return
				}
			} else if !onOwnSubdomain {
				abortWithWebMessage(c, http.StatusForbidden, "AGENT_ONLINE_TOPUP_DISABLED", common.NewMessage("Online top-up is not allowed on this domain."))
				return
			}
			c.Next()
			return
		}

		// 2. Agent sub-user online top-up (requires full ancestor chain Active AND AllowSubOnlineTopUp)
		sub, err := model.GetAgentSubUserByUserID(userID)
		if err != nil && !errors.Is(err, model.ErrAgentSubUserNotFound) {
			abortWithWebMessage(c, http.StatusServiceUnavailable, "AGENT_LOOKUP_FAILED", common.NewMessage("Database error, please contact the administrator"))
			return
		}
		if sub != nil {
			domainCtx := service.GetAgentDomainContext(c)
			if domainCtx == nil || domainCtx.Kind != service.DomainKindAgent || domainCtx.AgentID != sub.AgentID {
				abortWithWebMessage(c, http.StatusForbidden, "AGENT_ONLINE_TOPUP_DISABLED", common.NewMessage("Online top-up is not enabled for this account. Please contact your agent."))
				return
			}
			if sub.Status != model.AgentSubUserStatusActive {
				abortWithWebMessage(c, http.StatusForbidden, "AGENT_ONLINE_TOPUP_DISABLED", common.NewMessage("Online top-up is not enabled for this account. Please contact your agent."))
				return
			}
			chain, chainErr := model.GetAgentAncestorChain(model.DB, sub.AgentID)
			if chainErr != nil {
				if errors.Is(chainErr, model.ErrAgentNotFound) {
					abortWithWebMessage(c, http.StatusForbidden, "AGENT_ONLINE_TOPUP_DISABLED", common.NewMessage("Online top-up is not enabled for this account. Please contact your agent."))
					return
				}
				abortWithWebMessage(c, http.StatusServiceUnavailable, "AGENT_LOOKUP_FAILED", common.NewMessage("Database error, please contact the administrator"))
				return
			}
			if service.ResolveEffectiveAgentStatus(chain) != model.AgentStatusActive {
				abortWithWebMessage(c, http.StatusForbidden, "AGENT_ONLINE_TOPUP_DISABLED", common.NewMessage("Online top-up is not enabled for this account. Please contact your agent."))
				return
			}
			for _, a := range chain {
				if a == nil || !a.AllowsSubOnlineTopUp() {
					abortWithWebMessage(c, http.StatusForbidden, "AGENT_ONLINE_TOPUP_DISABLED", common.NewMessage("Online top-up is not enabled for this account. Please contact your agent."))
					return
				}
			}
			c.Next()
			return
		}

		// 3. Regular direct platform user
		c.Next()
	}
}

// AgentApplicationCheckRateLimit throttles real-time availability checks to
// 30 requests per minute per authenticated user to keep typing smooth while
// deterring automated enumeration.
func AgentApplicationCheckRateLimit() gin.HandlerFunc {
	return userRateLimitFactory(30, 60, "AGENT_APP_CHECK")
}
