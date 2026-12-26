package middleware

import "maps"

// agentAccessTokenRouteRules restricts all agent admin and console routes to
// browser sessions by default, preventing PATs from performing privileged
// funding, sub-user creation, or pricing mutations.
var agentAccessTokenRouteRules = map[string]accessTokenRouteRule{
	// Phase 1: platform admin agent routes
	"GET /api/admin/agents":                   accessTokenSessionRule,
	"POST /api/admin/agents":                  accessTokenSessionRule,
	"GET /api/admin/agents/reserved-prefixes": accessTokenSessionRule,
	"GET /api/admin/agents/audit-logs":        accessTokenSessionRule,
	"GET /api/admin/agents/:id":               accessTokenSessionRule,
	"PUT /api/admin/agents/:id":               accessTokenSessionRule,
	"POST /api/admin/agents/:id/fund":         accessTokenSessionRule,

	// Phase 2: agent console sub-user, ledger, site-config, and audit routes
	"GET /api/agent/sub-users":                          accessTokenSessionRule,
	"POST /api/agent/sub-users":                         accessTokenSessionRule,
	"PUT /api/agent/sub-users/:user_id":                 accessTokenSessionRule,
	"POST /api/agent/sub-users/:user_id/reset-password": accessTokenSessionRule,
	"POST /api/agent/sub-users/:user_id/transfer":       accessTokenSessionRule,
	"POST /api/agent/sub-users/:user_id/recall":         accessTokenSessionRule,
	"GET /api/agent/sub-users/:user_id/logs":            accessTokenSessionRule,
	"GET /api/agent/ledger":                             accessTokenSessionRule,
	"GET /api/agent/site-config":                        accessTokenSessionRule,
	"PUT /api/agent/site-config":                        accessTokenSessionRule,
	"GET /api/agent/audit-logs":                         accessTokenSessionRule,
}

func registerAgentAccessTokenRouteRules() {
	maps.Copy(accessTokenRouteRules, agentAccessTokenRouteRules)
}
