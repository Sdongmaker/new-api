package middleware

import (
	"errors"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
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
		if agent.Status == model.AgentStatusDisabled {
			abortWithWebMessage(c, http.StatusForbidden, "AGENT_DISABLED", common.NewMessage("Agent account has been disabled"))
			return
		}
		if agent.Status == model.AgentStatusSuspended && !allowSuspendedRead {
			abortWithWebMessage(c, http.StatusForbidden, "AGENT_SUSPENDED", common.NewMessage("Agent account is suspended"))
			return
		}
		c.Set(agentContextKey, agent)
		c.Set("agent_id", agent.ID)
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
