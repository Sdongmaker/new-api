package middleware

import "maps"

// agentAccessTokenRouteRules restricts all agent admin and console routes to
// browser sessions by default, preventing PATs from performing privileged
// funding, sub-user creation, or pricing mutations.
var agentAccessTokenRouteRules = map[string]accessTokenRouteRule{
	// Phase 1 & 3: platform admin agent routes
	"GET /api/admin/agents":                        accessTokenSessionRule,
	"POST /api/admin/agents":                       accessTokenSessionRule,
	"GET /api/admin/agents/reserved-prefixes":      accessTokenSessionRule,
	"GET /api/admin/agents/audit-logs":             accessTokenSessionRule,
	"GET /api/admin/agents/:id":                    accessTokenSessionRule,
	"PUT /api/admin/agents/:id":                    accessTokenSessionRule,
	"POST /api/admin/agents/:id/fund":              accessTokenSessionRule,
	"GET /api/admin/agents/:id/wholesale-rules":    accessTokenSessionRule,
	"PUT /api/admin/agents/:id/wholesale-rules":    accessTokenSessionRule,
	"GET /api/admin/agents/:id/reconcile":          accessTokenSessionRule,
	"GET /api/admin/agents/:id/reconcile-tree":     accessTokenSessionRule,
	"POST /api/admin/agents/:id/profit/settle-now": accessTokenSessionRule,

	// Phase 2 & 3: agent console routes
	"GET /api/agent/overview":                           accessTokenSessionRule,
	"GET /api/agent/reconcile":                          accessTokenSessionRule,
	"GET /api/agent/sub-users":                          accessTokenSessionRule,
	"POST /api/agent/sub-users":                         accessTokenSessionRule,
	"PUT /api/agent/sub-users/:user_id":                 accessTokenSessionRule,
	"POST /api/agent/sub-users/:user_id/reset-password": accessTokenSessionRule,
	"POST /api/agent/sub-users/:user_id/transfer":       accessTokenSessionRule,
	"POST /api/agent/sub-users/:user_id/recall":         accessTokenSessionRule,
	"GET /api/agent/sub-users/:user_id/logs":            accessTokenSessionRule,
	"GET /api/agent/sub-agents":                         accessTokenSessionRule,
	"POST /api/agent/sub-agents":                        accessTokenSessionRule,
	"PUT /api/agent/sub-agents/:id":                     accessTokenSessionRule,
	"GET /api/agent/sub-agents/:id/wholesale-rules":     accessTokenSessionRule,
	"PUT /api/agent/sub-agents/:id/wholesale-rules":     accessTokenSessionRule,
	"POST /api/agent/sub-agents/:id/transfer":           accessTokenSessionRule,
	"POST /api/agent/sub-agents/:id/recall":             accessTokenSessionRule,
	"GET /api/agent/sub-agents/:id/reconcile":           accessTokenSessionRule,
	"GET /api/agent/pricing/catalog":                    accessTokenSessionRule,
	"GET /api/agent/pricing/templates":                  accessTokenSessionRule,
	"POST /api/agent/pricing/templates":                 accessTokenSessionRule,
	"PUT /api/agent/pricing/templates/:id":              accessTokenSessionRule,
	"DELETE /api/agent/pricing/templates/:id":           accessTokenSessionRule,
	"GET /api/agent/pricing/templates/:id/rules":        accessTokenSessionRule,
	"PUT /api/agent/pricing/templates/:id/rules":        accessTokenSessionRule,
	"POST /api/agent/pricing/templates/:id/batch-bind":  accessTokenSessionRule,
	"GET /api/agent/ledger":                             accessTokenSessionRule,
	"GET /api/agent/profits":                            accessTokenSessionRule,
	"GET /api/agent/site-config":                        accessTokenSessionRule,
	"PUT /api/agent/site-config":                        accessTokenSessionRule,
	"GET /api/agent/audit-logs":                         accessTokenSessionRule,

	// Self-service agent applications (Session-only)
	"GET /api/agent/application/eligibility":             accessTokenSessionRule,
	"GET /api/agent/application/check-availability":      accessTokenSessionRule,
	"GET /api/agent/application/mine":                    accessTokenSessionRule,
	"POST /api/agent/application":                        accessTokenSessionRule,
	"POST /api/agent/application/:id/withdraw":           accessTokenSessionRule,
	"POST /api/agent/application/abandon-pending-orders": accessTokenSessionRule,
	"GET /api/admin/agent-applications":                  accessTokenSessionRule,
	"POST /api/admin/agent-applications/:id/approve":     accessTokenSessionRule,
	"POST /api/admin/agent-applications/:id/reject":      accessTokenSessionRule,

	// Agent subdomain brokered OAuth (Session-only; never reachable by PAT)
	"POST /api/agent/oauth/start":             accessTokenSessionRule,
	"GET /api/agent/oauth/callback/:provider": accessTokenSessionRule,
	"POST /api/agent/oauth/exchange":          accessTokenSessionRule,

	// Bot internal contract API (static X-Bot-Secret only; never reachable by PAT)
	"GET /api/internal/bot/users/lookup":   accessTokenSessionRule,
	"POST /api/internal/bot/wallet/adjust": accessTokenSessionRule,
	"POST /api/internal/bot/grant-quota":   accessTokenSessionRule,
}

func registerAgentAccessTokenRouteRules() {
	maps.Copy(accessTokenRouteRules, agentAccessTokenRouteRules)
}
