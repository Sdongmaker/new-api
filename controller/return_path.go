package controller

import (
	"strings"

	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
)

func paymentReturnPath(suffix string) string {
	base := strings.TrimRight(system_setting.ServerAddress, "/")
	return base + suffix
}

// FORK-MOUNT: agent — return to verified active agent subdomain instead of primary domain
func paymentReturnPathForRequest(c *gin.Context, suffix string) string {
	if domainCtx := service.GetAgentDomainContext(c); domainCtx != nil &&
		domainCtx.Kind == service.DomainKindAgent && domainCtx.Snapshot != nil {
		return "https://" + domainCtx.Snapshot.Prefix + "." + agent_setting.RootDomain() + suffix
	}
	return paymentReturnPath(suffix)
}
