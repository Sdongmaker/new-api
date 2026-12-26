package middleware

import (
	"fmt"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/gin-gonic/gin"
)

// CheckAgentTokenAccess runs at the end of TokenAuth to verify agent/sub-user
// status, API host isolation (Spec #5), and allowed group constraints before
// entering relay distribution.
func CheckAgentTokenAccess(c *gin.Context, userID int) bool {
	if !agent_setting.IsEnabled() || userID <= 0 {
		return true
	}
	relayCtx, err := service.ResolveAgentRelayContextForUser(userID)
	if err != nil {
		abortWithOpenAiMessage(c, http.StatusInternalServerError, "Failed to verify agent access")
		return false
	}
	if relayCtx == nil {
		return true
	}

	if relayCtx.Agent == nil || relayCtx.Agent.Status != model.AgentStatusActive {
		abortTokenAuthMessage(c, http.StatusForbidden, "Agent account is suspended or disabled", "AGENT_SUSPENDED")
		return false
	}
	if relayCtx.IsSubUser && (relayCtx.SubUser == nil || relayCtx.SubUser.Status != model.AgentSubUserStatusActive) {
		abortTokenAuthMessage(c, http.StatusForbidden, "Account has been disabled by your agent", "AGENT_SUB_USER_DISABLED")
		return false
	}

	domainCtx := service.GetAgentDomainContext(c)
	if domainCtx != nil {
		if domainCtx.Kind == service.DomainKindAgent && domainCtx.AgentID != relayCtx.Agent.ID {
			abortTokenAuthMessage(c, http.StatusForbidden, "API key is not allowed on this domain", "AGENT_DOMAIN_MISMATCH")
			return false
		}
		if relayCtx.IsSubUser && domainCtx.Kind == service.DomainKindPrimary && relayCtx.Agent.EnforceAPIHostIsolation != 0 {
			abortTokenAuthMessage(c, http.StatusForbidden, "API key must be used on your agent's dedicated domain", "AGENT_DOMAIN_MISMATCH")
			return false
		}
	}

	if len(relayCtx.EffectiveAllowedGroups) > 0 {
		usingGroup := common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
		if usingGroup == "auto" {
			var candidates []string
			if raw, ok := common.GetContextKey(c, constant.ContextKeyTokenAutoGroups); ok {
				if list, ok := raw.([]string); ok && len(list) > 0 {
					candidates = list
				}
			}
			if len(candidates) == 0 {
				userGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup)
				candidates = service.GetUserAutoGroup(userGroup)
			}
			filtered := make([]string, 0, len(candidates))
			for _, g := range candidates {
				if service.IsGroupAllowedByWhitelist(relayCtx.EffectiveAllowedGroups, g) {
					filtered = append(filtered, g)
				}
			}
			if len(filtered) == 0 {
				abortTokenAuthMessage(c, http.StatusForbidden, "No allowed group available for this account", "AGENT_GROUP_FORBIDDEN")
				return false
			}
			common.SetContextKey(c, constant.ContextKeyTokenAutoGroups, filtered)
		} else if usingGroup != "" && !service.IsGroupAllowedByWhitelist(relayCtx.EffectiveAllowedGroups, usingGroup) {
			abortTokenAuthMessage(c, http.StatusForbidden, fmt.Sprintf("Group '%s' is not allowed for this account", usingGroup), "AGENT_GROUP_FORBIDDEN")
			return false
		}
	}

	service.SetAgentRelayContext(c, relayCtx)
	return true
}

// CheckAgentRelayLimits runs inside Distribute() before channel selection to
// enforce model whitelists and sub-user daily/total consumption quotas.
func CheckAgentRelayLimits(c *gin.Context, modelName string) bool {
	if !agent_setting.IsEnabled() {
		return true
	}
	relayCtx := service.GetAgentRelayContext(c)
	if relayCtx == nil {
		userID := c.GetInt("id")
		if userID <= 0 {
			return true
		}
		var err error
		relayCtx, err = service.ResolveAgentRelayContextForUser(userID)
		if err != nil || relayCtx == nil {
			return true
		}
		service.SetAgentRelayContext(c, relayCtx)
	}

	if modelName != "" && !service.IsModelAllowedByWhitelist(relayCtx.EffectiveAllowedModels, modelName) {
		abortWithOpenAiMessage(c, http.StatusForbidden, fmt.Sprintf("Model '%s' is not allowed for this account", modelName), "AGENT_MODEL_FORBIDDEN")
		return false
	}

	if relayCtx.IsSubUser && relayCtx.SubUser != nil {
		if relayCtx.SubUser.DailyQuotaLimit > 0 {
			dailyUsed, err := service.GetSubUserDailyConsumedQuota(relayCtx.SubUser.UserID)
			if err == nil && dailyUsed >= relayCtx.SubUser.DailyQuotaLimit {
				abortWithOpenAiMessage(c, http.StatusTooManyRequests, "Daily quota limit exceeded", "AGENT_DAILY_QUOTA_EXCEEDED")
				return false
			}
		}
		if relayCtx.SubUser.TotalQuotaLimit > 0 {
			totalUsed, err := service.GetSubUserTotalConsumedQuota(relayCtx.SubUser.UserID)
			if err == nil && totalUsed >= relayCtx.SubUser.TotalQuotaLimit {
				abortWithOpenAiMessage(c, http.StatusForbidden, "Total quota limit exceeded", "AGENT_TOTAL_QUOTA_EXCEEDED")
				return false
			}
		}
	}

	return true
}
