package middleware

import (
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// CheckAgentTokenAccess runs at the end of TokenAuth to verify agent/sub-user
// status, API host isolation (Spec #5), and allowed group constraints before
// entering relay distribution.
func CheckAgentTokenAccess(c *gin.Context, userID int) bool {
	if checkErr := service.CheckAgentTokenPolicy(c, userID, true); checkErr != nil {
		abortTokenAuthMessage(c, checkErr.StatusCode, checkErr.Message, types.ErrorCode(checkErr.Code))
		return false
	}
	return true
}

// CheckAgentTokenReadOnlyAccess runs in TokenAuthReadOnly to enforce agent/sub-user
// status and API host isolation on read-only token queries (/api/usage/token, /api/log/token) (P1-5).
func CheckAgentTokenReadOnlyAccess(c *gin.Context, userID int) bool {
	if checkErr := service.CheckAgentTokenPolicy(c, userID, false); checkErr != nil {
		abortTokenAuthMessage(c, checkErr.StatusCode, checkErr.Message, types.ErrorCode(checkErr.Code))
		return false
	}
	return true
}

// CheckAgentRelayLimits runs inside Distribute() before channel selection to
// enforce status, host isolation, group/model whitelists, and daily/total quotas
// (covering both API Token routes and Playground routes — P0-2, P0-4, P1-2).
func CheckAgentRelayLimits(c *gin.Context, modelName string) bool {
	if checkErr := service.CheckAgentRelayAccess(c, modelName); checkErr != nil {
		abortWithOpenAiMessage(c, checkErr.StatusCode, checkErr.Message, types.ErrorCode(checkErr.Code))
		return false
	}
	return true
}

// CheckAgentRelayGroup validates ContextKeyUsingGroup after Playground overrides
// the requested group (P0-4).
func CheckAgentRelayGroup(c *gin.Context) bool {
	if checkErr := service.CheckAgentRelayGroup(c); checkErr != nil {
		abortWithOpenAiMessage(c, checkErr.StatusCode, checkErr.Message, types.ErrorCode(checkErr.Code))
		return false
	}
	return true
}
