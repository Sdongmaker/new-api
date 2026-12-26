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
}

func registerAgentAccessTokenRouteRules() {
	maps.Copy(accessTokenRouteRules, agentAccessTokenRouteRules)
}
