package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
)

const (
	agentRelayContextKey       = "agent_relay_ctx"
	agentPreReserveContextKey  = "agent_pre_reserve_quota"
	agentPreReserveUserContext = "agent_pre_reserve_user"
)

var agentDailyLocation = func() *time.Location {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return time.FixedZone("CST", 8*3600)
	}
	return loc
}()

// agentInFlightMu guards in-flight pre-consumed quota reservations per sub-user
// to prevent concurrent TOCTOU bursts from exceeding daily/total limits (P1-2).
var (
	agentInFlightMu    sync.Mutex
	agentInFlightQuota = make(map[int]int64)
)

type AgentRelayContext struct {
	IsAgentSelf                      bool
	IsSubUser                        bool
	Agent                            *model.Agent
	AncestorChain                    []*model.Agent
	SubUser                          *model.AgentSubUser
	EffectiveStatus                  int
	EffectiveAllowedModels           []string
	ModelRestricted                  bool
	EffectiveAllowedGroups           []string
	GroupRestricted                  bool
	EffectiveEnforceAPIHostIsolation bool
	EffectiveAllowSubOnlineTopUp     bool
	EffectiveAllowSelfOnlineTopUp    bool
}

type AgentRelayCheckError struct {
	StatusCode int
	Code       string
	Message    string
}

func (e *AgentRelayCheckError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

func SetAgentRelayContext(c *gin.Context, ctx *AgentRelayContext) {
	if c == nil || ctx == nil {
		return
	}
	c.Set(agentRelayContextKey, ctx)
}

func GetAgentRelayContext(c *gin.Context) *AgentRelayContext {
	if c == nil {
		return nil
	}
	if v, ok := c.Get(agentRelayContextKey); ok {
		if ctx, ok := v.(*AgentRelayContext); ok {
			return ctx
		}
	}
	return nil
}

// ResolveAgentRelayContextForUser loads the agent or sub-user relationship and
// resolves the full ancestor chain's effective status, whitelists, and cascade flags.
// Returns (nil, nil) when userID is a regular platform user (not agent or sub-user).
func ResolveAgentRelayContextForUser(userID int) (*AgentRelayContext, error) {
	if !agent_setting.IsEnabled() || userID <= 0 || model.DB == nil {
		return nil, nil
	}
	if sub, err := model.GetAgentSubUserByUserID(userID); err == nil && sub != nil {
		chain, err := model.GetAgentAncestorChain(model.DB, sub.AgentID)
		if err != nil {
			return nil, err
		}
		agent := chain[len(chain)-1]
		modelLayers := make([][]string, 0, len(chain)+1)
		groupLayers := make([][]string, 0, len(chain)+1)
		enforceHostIsolation := false
		allowSubTopUp := true
		for _, a := range chain {
			modelLayers = append(modelLayers, a.AllowedModels)
			groupLayers = append(groupLayers, a.AllowedGroups)
			if a.EnforceAPIHostIsolation != 0 {
				enforceHostIsolation = true
			}
			if !a.AllowsSubOnlineTopUp() {
				allowSubTopUp = false
			}
		}
		modelLayers = append(modelLayers, sub.AllowedModels)
		groupLayers = append(groupLayers, sub.AllowedGroups)
		models, modelRestricted := IntersectAllowedChain(modelLayers...)
		groups, groupRestricted := IntersectAllowedChain(groupLayers...)
		return &AgentRelayContext{
			IsSubUser:                        true,
			Agent:                            agent,
			AncestorChain:                    chain,
			SubUser:                          sub,
			EffectiveStatus:                  ResolveEffectiveAgentStatus(chain),
			EffectiveAllowedModels:           models,
			ModelRestricted:                  modelRestricted,
			EffectiveAllowedGroups:           groups,
			GroupRestricted:                  groupRestricted,
			EffectiveEnforceAPIHostIsolation: enforceHostIsolation,
			EffectiveAllowSubOnlineTopUp:     allowSubTopUp,
		}, nil
	} else if err != nil && !errors.Is(err, model.ErrAgentSubUserNotFound) {
		return nil, err
	}

	if agent, err := model.GetAgentByUserID(userID); err == nil && agent != nil {
		chain, err := model.GetAgentAncestorChain(model.DB, agent.ID)
		if err != nil {
			return nil, err
		}
		leaf := chain[len(chain)-1]
		modelLayers := make([][]string, 0, len(chain))
		groupLayers := make([][]string, 0, len(chain))
		enforceHostIsolation := false
		allowSubTopUp := true
		for _, a := range chain {
			modelLayers = append(modelLayers, a.AllowedModels)
			groupLayers = append(groupLayers, a.AllowedGroups)
			if a.EnforceAPIHostIsolation != 0 {
				enforceHostIsolation = true
			}
			if !a.AllowsSubOnlineTopUp() {
				allowSubTopUp = false
			}
		}
		models, modelRestricted := IntersectAllowedChain(modelLayers...)
		groups, groupRestricted := IntersectAllowedChain(groupLayers...)
		effStatus := ResolveEffectiveAgentStatus(chain)
		return &AgentRelayContext{
			IsAgentSelf:                      true,
			Agent:                            leaf,
			AncestorChain:                    chain,
			EffectiveStatus:                  effStatus,
			EffectiveAllowedModels:           models,
			ModelRestricted:                  modelRestricted,
			EffectiveAllowedGroups:           groups,
			GroupRestricted:                  groupRestricted,
			EffectiveEnforceAPIHostIsolation: enforceHostIsolation,
			EffectiveAllowSubOnlineTopUp:     allowSubTopUp,
			EffectiveAllowSelfOnlineTopUp:    leaf.AllowsSelfOnlineTopUp() && effStatus == model.AgentStatusActive,
		}, nil
	} else if err != nil && !errors.Is(err, model.ErrAgentNotFound) {
		return nil, err
	}
	return nil, nil
}

// IntersectAllowedChain intersects an arbitrary number of whitelist layers
// monotonically (L1 -> L2 -> L3 -> SubUser). Any non-empty layer sets
// restricted=true; an empty intersection with restricted=true is strictly Fail-Close.
func IntersectAllowedChain(layers ...[]string) (allowed []string, restricted bool) {
	return model.IntersectAllowedPolicy(layers...)
}

// IntersectAllowedLists intersects a parent whitelist with a child whitelist.
func IntersectAllowedLists(parent, child []string) (allowed []string, restricted bool) {
	return IntersectAllowedChain(parent, child)
}

// IsModelAllowedByPolicy checks modelName against a whitelist with an explicit
// restricted flag. When restricted is true and whitelist is empty, denies all (Fail-Close).
func IsModelAllowedByPolicy(whitelist []string, restricted bool, modelName string) bool {
	if !restricted {
		return true
	}
	if len(whitelist) == 0 {
		return false
	}
	if slices.Contains(whitelist, modelName) {
		return true
	}
	matched := ratio_setting.RoutingMatchModelName(modelName)
	return matched != "" && slices.Contains(whitelist, matched)
}

// IsGroupAllowedByPolicy checks group against a whitelist with an explicit
// restricted flag. When restricted is true and whitelist is empty, denies all (Fail-Close).
func IsGroupAllowedByPolicy(whitelist []string, restricted bool, group string) bool {
	if !restricted {
		return true
	}
	if len(whitelist) == 0 {
		return false
	}
	return slices.Contains(whitelist, group)
}

// IsModelAllowedByWhitelist checks modelName when whitelist length > 0 implies restriction.
func IsModelAllowedByWhitelist(whitelist []string, modelName string) bool {
	return IsModelAllowedByPolicy(whitelist, len(whitelist) > 0, modelName)
}

// IsGroupAllowedByWhitelist checks group when whitelist length > 0 implies restriction.
func IsGroupAllowedByWhitelist(whitelist []string, group string) bool {
	return IsGroupAllowedByPolicy(whitelist, len(whitelist) > 0, group)
}

// CheckAgentTokenPolicy validates agent/sub-user active status, API host isolation
// (Spec #5), and allowed group constraints (including auto group pruning).
// Safe for both TokenAuth, TokenAuthReadOnly, Playground, and Responses WS.
func CheckAgentTokenPolicy(c *gin.Context, userID int, enforceGroup bool) *AgentRelayCheckError {
	if !agent_setting.IsEnabled() || userID <= 0 {
		return nil
	}
	relayCtx := GetAgentRelayContext(c)
	if relayCtx == nil {
		var err error
		relayCtx, err = ResolveAgentRelayContextForUser(userID)
		if err != nil {
			return &AgentRelayCheckError{
				StatusCode: http.StatusServiceUnavailable,
				Code:       "AGENT_LOOKUP_FAILED",
				Message:    "Failed to verify agent access",
			}
		}
		if relayCtx == nil {
			return nil
		}
		SetAgentRelayContext(c, relayCtx)
	}

	effStatus := relayCtx.EffectiveStatus
	if effStatus == 0 && relayCtx.Agent != nil {
		effStatus = relayCtx.Agent.Status
	}
	if relayCtx.Agent == nil || effStatus != model.AgentStatusActive {
		return &AgentRelayCheckError{
			StatusCode: http.StatusForbidden,
			Code:       "AGENT_SUSPENDED",
			Message:    "Agent account is suspended or disabled",
		}
	}
	if relayCtx.IsSubUser && (relayCtx.SubUser == nil || relayCtx.SubUser.Status != model.AgentSubUserStatusActive) {
		return &AgentRelayCheckError{
			StatusCode: http.StatusForbidden,
			Code:       "AGENT_SUB_USER_DISABLED",
			Message:    "Account has been disabled by your agent",
		}
	}

	domainCtx := GetAgentDomainContext(c)
	if domainCtx != nil {
		if domainCtx.Kind == DomainKindAgent && domainCtx.AgentID != relayCtx.Agent.ID {
			return &AgentRelayCheckError{
				StatusCode: http.StatusForbidden,
				Code:       "AGENT_DOMAIN_MISMATCH",
				Message:    "API key is not allowed on this domain",
			}
		}
		enforceHostIsolation := relayCtx.EffectiveEnforceAPIHostIsolation || relayCtx.Agent.EnforceAPIHostIsolation != 0
		if (relayCtx.IsSubUser || (relayCtx.IsAgentSelf && relayCtx.Agent.EffectiveLevel() > 1)) && domainCtx.Kind == DomainKindPrimary && enforceHostIsolation {
			return &AgentRelayCheckError{
				StatusCode: http.StatusForbidden,
				Code:       "AGENT_DOMAIN_MISMATCH",
				Message:    "API key must be used on your agent's dedicated domain",
			}
		}
	}

	if enforceGroup {
		if groupErr := CheckAgentRelayGroup(c); groupErr != nil {
			return groupErr
		}
	}
	return nil
}

// CheckAgentRelayGroup validates ContextKeyUsingGroup (including pruning "auto"
// candidate groups) against the active AgentRelayContext (P0-2 & P0-4).
func CheckAgentRelayGroup(c *gin.Context) *AgentRelayCheckError {
	if !agent_setting.IsEnabled() || c == nil {
		return nil
	}
	relayCtx := GetAgentRelayContext(c)
	if relayCtx == nil {
		userID := c.GetInt("id")
		if userID <= 0 {
			return nil
		}
		var err error
		relayCtx, err = ResolveAgentRelayContextForUser(userID)
		if err != nil {
			return &AgentRelayCheckError{
				StatusCode: http.StatusServiceUnavailable,
				Code:       "AGENT_LOOKUP_FAILED",
				Message:    "Failed to verify agent access",
			}
		}
		if relayCtx == nil {
			return nil
		}
		SetAgentRelayContext(c, relayCtx)
	}
	if !relayCtx.GroupRestricted {
		return nil
	}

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
			candidates = GetUserAutoGroup(userGroup)
		}
		filtered := make([]string, 0, len(candidates))
		for _, g := range candidates {
			if IsGroupAllowedByPolicy(relayCtx.EffectiveAllowedGroups, relayCtx.GroupRestricted, g) {
				filtered = append(filtered, g)
			}
		}
		if len(filtered) == 0 {
			return &AgentRelayCheckError{
				StatusCode: http.StatusForbidden,
				Code:       "AGENT_GROUP_FORBIDDEN",
				Message:    "No allowed group available for this account",
			}
		}
		common.SetContextKey(c, constant.ContextKeyTokenAutoGroups, filtered)
		return nil
	}

	if usingGroup != "" && !IsGroupAllowedByPolicy(relayCtx.EffectiveAllowedGroups, relayCtx.GroupRestricted, usingGroup) {
		return &AgentRelayCheckError{
			StatusCode: http.StatusForbidden,
			Code:       "AGENT_GROUP_FORBIDDEN",
			Message:    fmt.Sprintf("Group '%s' is not allowed for this account", usingGroup),
		}
	}
	return nil
}

// CheckAgentRelayAccess is the single authoritative relay policy enforcement point
// shared by Distribute (HTTP + Playground), Responses WebSocket (P0-3), and
// remix origin-task resolution (P2-4).
func CheckAgentRelayAccess(c *gin.Context, modelName string) *AgentRelayCheckError {
	if !agent_setting.IsEnabled() || c == nil {
		return nil
	}
	userID := c.GetInt("id")
	if userID <= 0 {
		return nil
	}
	// Always validate status, host isolation, and group constraints (covers Playground P0-4).
	if err := CheckAgentTokenPolicy(c, userID, true); err != nil {
		return err
	}
	relayCtx := GetAgentRelayContext(c)
	if relayCtx == nil {
		return nil
	}

	if modelName != "" && !IsModelAllowedByPolicy(relayCtx.EffectiveAllowedModels, relayCtx.ModelRestricted, modelName) {
		return &AgentRelayCheckError{
			StatusCode: http.StatusForbidden,
			Code:       "AGENT_MODEL_FORBIDDEN",
			Message:    fmt.Sprintf("Model '%s' is not allowed for this account", modelName),
		}
	}

	if relayCtx.IsSubUser && relayCtx.SubUser != nil {
		inFlight := getSubUserInFlightQuota(relayCtx.SubUser.UserID)
		if relayCtx.SubUser.DailyQuotaLimit > 0 {
			dailyUsed, err := GetSubUserDailyConsumedQuota(relayCtx.SubUser.UserID)
			if err != nil {
				// P1-2: Fail-Close on DB error.
				return &AgentRelayCheckError{
					StatusCode: http.StatusServiceUnavailable,
					Code:       "AGENT_QUOTA_CHECK_FAILED",
					Message:    "Failed to verify daily quota limit",
				}
			}
			if dailyUsed+inFlight >= relayCtx.SubUser.DailyQuotaLimit {
				return &AgentRelayCheckError{
					StatusCode: http.StatusTooManyRequests,
					Code:       "AGENT_DAILY_QUOTA_EXCEEDED",
					Message:    "Daily quota limit exceeded",
				}
			}
		}
		if relayCtx.SubUser.TotalQuotaLimit > 0 {
			totalUsed, err := GetSubUserTotalConsumedQuota(relayCtx.SubUser.UserID)
			if err != nil {
				// P1-2: Fail-Close on DB error.
				return &AgentRelayCheckError{
					StatusCode: http.StatusServiceUnavailable,
					Code:       "AGENT_QUOTA_CHECK_FAILED",
					Message:    "Failed to verify total quota limit",
				}
			}
			if totalUsed+inFlight >= relayCtx.SubUser.TotalQuotaLimit {
				return &AgentRelayCheckError{
					StatusCode: http.StatusForbidden,
					Code:       "AGENT_TOTAL_QUOTA_EXCEEDED",
					Message:    "Total quota limit exceeded",
				}
			}
		}
	}
	return nil
}

// ReserveAgentPreConsumeQuota atomically checks and reserves preConsumedQuota
// against sub-user daily/total limits before upstream invocation (P1-2 burst guard).
func ReserveAgentPreConsumeQuota(c *gin.Context, userID int, preConsumedQuota int) error {
	if !agent_setting.IsEnabled() || c == nil || userID <= 0 || preConsumedQuota <= 0 {
		return nil
	}
	relayCtx := GetAgentRelayContext(c)
	if relayCtx == nil {
		var err error
		relayCtx, err = ResolveAgentRelayContextForUser(userID)
		if err != nil {
			return errors.New("failed to verify agent quota limit")
		}
		if relayCtx == nil {
			return nil
		}
		SetAgentRelayContext(c, relayCtx)
	}
	if !relayCtx.IsSubUser || relayCtx.SubUser == nil {
		return nil
	}
	dailyLimit := relayCtx.SubUser.DailyQuotaLimit
	totalLimit := relayCtx.SubUser.TotalQuotaLimit
	if dailyLimit <= 0 && totalLimit <= 0 {
		return nil
	}

	var dailyUsed, totalUsed int64
	var err error
	if dailyLimit > 0 {
		dailyUsed, err = GetSubUserDailyConsumedQuota(userID)
		if err != nil {
			return errors.New("failed to verify daily quota limit")
		}
	}
	if totalLimit > 0 {
		totalUsed, err = GetSubUserTotalConsumedQuota(userID)
		if err != nil {
			return errors.New("failed to verify total quota limit")
		}
	}

	reserve := int64(preConsumedQuota)
	// Release any prior reservation on the same request context (e.g. cross-group retry).
	ReleaseAgentPreConsumeQuota(c)

	agentInFlightMu.Lock()
	inFlight := agentInFlightQuota[userID]
	if dailyLimit > 0 && dailyUsed+inFlight+reserve > dailyLimit {
		agentInFlightMu.Unlock()
		return errors.New("daily quota limit exceeded")
	}
	if totalLimit > 0 && totalUsed+inFlight+reserve > totalLimit {
		agentInFlightMu.Unlock()
		return errors.New("total quota limit exceeded")
	}
	agentInFlightQuota[userID] = inFlight + reserve
	agentInFlightMu.Unlock()

	c.Set(agentPreReserveContextKey, reserve)
	c.Set(agentPreReserveUserContext, userID)
	return nil
}

// ReleaseAgentPreConsumeQuota releases any in-flight quota reservation held by c.
func ReleaseAgentPreConsumeQuota(c *gin.Context) {
	if c == nil {
		return
	}
	v, ok := c.Get(agentPreReserveContextKey)
	if !ok {
		return
	}
	reserve, ok := v.(int64)
	if !ok || reserve <= 0 {
		return
	}
	userID := c.GetInt(agentPreReserveUserContext)
	c.Set(agentPreReserveContextKey, int64(0))
	if userID <= 0 {
		return
	}
	agentInFlightMu.Lock()
	next := agentInFlightQuota[userID] - reserve
	if next <= 0 {
		delete(agentInFlightQuota, userID)
	} else {
		agentInFlightQuota[userID] = next
	}
	agentInFlightMu.Unlock()
}

func getSubUserInFlightQuota(userID int) int64 {
	agentInFlightMu.Lock()
	defer agentInFlightMu.Unlock()
	return agentInFlightQuota[userID]
}

// FilterModelsForAgentContext filters a list of model names by agent/sub-user whitelist.
func FilterModelsForAgentContext(c *gin.Context, userID int, models []string) []string {
	if !agent_setting.IsEnabled() || len(models) == 0 {
		return models
	}
	relayCtx := GetAgentRelayContext(c)
	if relayCtx == nil && userID > 0 {
		relayCtx, _ = ResolveAgentRelayContextForUser(userID)
	}
	if relayCtx != nil {
		if !relayCtx.ModelRestricted {
			return models
		}
		out := make([]string, 0, len(models))
		for _, m := range models {
			if IsModelAllowedByPolicy(relayCtx.EffectiveAllowedModels, relayCtx.ModelRestricted, m) {
				out = append(out, m)
			}
		}
		return out
	}
	domainCtx := GetAgentDomainContext(c)
	if domainCtx != nil && domainCtx.Kind == DomainKindAgent && domainCtx.Snapshot != nil {
		snap := domainCtx.Snapshot
		restricted := snap.EffectiveAllowedModelsRestricted || len(snap.AllowedModels) > 0
		allowed := snap.EffectiveAllowedModels
		if !snap.EffectiveAllowedModelsRestricted && len(snap.AllowedModels) > 0 {
			allowed = snap.AllowedModels
		}
		if restricted {
			out := make([]string, 0, len(models))
			for _, m := range models {
				if IsModelAllowedByPolicy(allowed, true, m) {
					out = append(out, m)
				}
			}
			return out
		}
	}
	return models
}

// IsModelAllowedForAgentContext checks a single model against the active agent/sub-user whitelist.
func IsModelAllowedForAgentContext(c *gin.Context, userID int, modelName string) bool {
	if !agent_setting.IsEnabled() {
		return true
	}
	relayCtx := GetAgentRelayContext(c)
	if relayCtx == nil && userID > 0 {
		relayCtx, _ = ResolveAgentRelayContextForUser(userID)
	}
	if relayCtx != nil {
		return IsModelAllowedByPolicy(relayCtx.EffectiveAllowedModels, relayCtx.ModelRestricted, modelName)
	}
	domainCtx := GetAgentDomainContext(c)
	if domainCtx != nil && domainCtx.Kind == DomainKindAgent && domainCtx.Snapshot != nil {
		snap := domainCtx.Snapshot
		restricted := snap.EffectiveAllowedModelsRestricted || len(snap.AllowedModels) > 0
		allowed := snap.EffectiveAllowedModels
		if !snap.EffectiveAllowedModelsRestricted && len(snap.AllowedModels) > 0 {
			allowed = snap.AllowedModels
		}
		return IsModelAllowedByPolicy(allowed, restricted, modelName)
	}
	return true
}

func resolveEffectiveGroupPolicyForRequest(c *gin.Context, userID int) (allowed []string, restricted bool) {
	if !agent_setting.IsEnabled() {
		return nil, false
	}
	relayCtx := GetAgentRelayContext(c)
	if relayCtx == nil && userID > 0 {
		relayCtx, _ = ResolveAgentRelayContextForUser(userID)
	}
	if relayCtx != nil {
		return relayCtx.EffectiveAllowedGroups, relayCtx.GroupRestricted
	}
	domainCtx := GetAgentDomainContext(c)
	if domainCtx != nil && domainCtx.Kind == DomainKindAgent && domainCtx.Snapshot != nil {
		snap := domainCtx.Snapshot
		if snap.EffectiveAllowedGroupsRestricted {
			return snap.EffectiveAllowedGroups, true
		}
		if len(snap.AllowedGroups) > 0 {
			return snap.AllowedGroups, true
		}
	}
	return nil, false
}

// FilterGroupsForAgentContext filters a slice of group names by effective allowed groups (P1-4).
func FilterGroupsForAgentContext(c *gin.Context, userID int, groups []string) []string {
	allowed, restricted := resolveEffectiveGroupPolicyForRequest(c, userID)
	if !restricted {
		return groups
	}
	out := make([]string, 0, len(groups))
	for _, g := range groups {
		if IsGroupAllowedByPolicy(allowed, restricted, g) {
			out = append(out, g)
		}
	}
	return out
}

// FilterGroupsMapForAgentContext filters a group map (e.g. /api/user/groups) by
// effective allowed groups (P1-4). Keeps "auto" only if at least one non-auto group remains.
func FilterGroupsMapForAgentContext[V any](c *gin.Context, userID int, groups map[string]V) map[string]V {
	allowed, restricted := resolveEffectiveGroupPolicyForRequest(c, userID)
	if !restricted {
		return groups
	}
	out := make(map[string]V, len(groups))
	nonAutoCount := 0
	for g, v := range groups {
		if g == "auto" {
			continue
		}
		if IsGroupAllowedByPolicy(allowed, restricted, g) {
			out[g] = v
			nonAutoCount++
		}
	}
	if autoVal, ok := groups["auto"]; ok && nonAutoCount > 0 {
		out["auto"] = autoVal
	}
	return out
}

func agentDailyKey(subUserID int, now time.Time) (key string, dayStartUnix int64) {
	local := now.In(agentDailyLocation)
	dayStart := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, agentDailyLocation)
	return fmt.Sprintf("agent:sub:daily:%d:%s", subUserID, local.Format("20060102")), dayStart.Unix()
}

func isSameAgentDailyDate(tsUnix int64, now time.Time) bool {
	if tsUnix <= 0 {
		return true
	}
	recLocal := time.Unix(tsUnix, 0).In(agentDailyLocation)
	nowLocal := now.In(agentDailyLocation)
	return recLocal.Year() == nowLocal.Year() && recLocal.Month() == nowLocal.Month() && recLocal.Day() == nowLocal.Day()
}

// GetSubUserDailyConsumedQuota returns today's net retail quota consumed by subUserID.
// Cold cache backfill uses SETNX so it never overwrites concurrent IncrBy mutations (P1-2).
func GetSubUserDailyConsumedQuota(subUserID int) (int64, error) {
	if subUserID <= 0 || model.DB == nil {
		return 0, nil
	}
	now := time.Now()
	redisKey, dayStart := agentDailyKey(subUserID, now)
	if common.RedisEnabled && common.RDB != nil {
		raw, err := common.RDB.Get(context.Background(), redisKey).Result()
		if err == nil {
			if v, parseErr := strconv.ParseInt(strings.TrimSpace(raw), 10, 64); parseErr == nil {
				return max(v, 0), nil
			}
		}
	}
	var sum int64
	if err := model.DB.Model(&model.AgentProfitRecord{}).
		Where("sub_user_id = ? AND consume_source = ? AND is_leaf_hop = 1 AND status IN ? AND created_at >= ?",
			subUserID, model.AgentConsumeSourceSubUser,
			[]string{model.AgentProfitStatusPending, model.AgentProfitStatusSettled}, dayStart).
		Select("COALESCE(SUM(retail_quota), 0)").
		Scan(&sum).Error; err != nil {
		return 0, err
	}
	if common.RedisEnabled && common.RDB != nil {
		// SETNX avoids clobbering concurrent IncrBy updates during cold cache fill.
		_ = common.RDB.SetNX(context.Background(), redisKey, sum, 48*time.Hour).Err()
	}
	return max(sum, 0), nil
}

// AdjustSubUserDailyConsumedQuota adjusts the cached daily retail counter on
// consumption/refund. Cross-midnight refunds (recordCreatedAt on an earlier day
// in Asia/Shanghai) never pollute today's Redis key (P1-2).
func AdjustSubUserDailyConsumedQuota(subUserID int, delta int64, recordCreatedAt int64) {
	if subUserID <= 0 || delta == 0 || !common.RedisEnabled || common.RDB == nil {
		return
	}
	now := time.Now()
	if !isSameAgentDailyDate(recordCreatedAt, now) {
		return
	}
	redisKey, _ := agentDailyKey(subUserID, now)
	ctx := context.Background()
	exists, err := common.RDB.Exists(ctx, redisKey).Result()
	if err != nil || exists == 0 {
		return
	}
	_ = common.RDB.IncrBy(ctx, redisKey, delta).Err()
	_ = common.RDB.Expire(ctx, redisKey, 48*time.Hour).Err()
}

// GetSubUserTotalConsumedQuota returns cumulative net consumed quota for subUserID.
// Accounts for both users.used_quota and main-DB agent_profit_records so enabling
// BatchUpdateEnabled cannot delay total quota enforcement (P1-2).
func GetSubUserTotalConsumedQuota(subUserID int) (int64, error) {
	if subUserID <= 0 || model.DB == nil {
		return 0, nil
	}
	used, err := model.GetUserUsedQuota(subUserID)
	if err != nil {
		return 0, err
	}
	var profitRetailSum int64
	if err := model.DB.Model(&model.AgentProfitRecord{}).
		Where("sub_user_id = ? AND consume_source = ? AND is_leaf_hop = 1 AND status IN ?",
			subUserID, model.AgentConsumeSourceSubUser,
			[]string{model.AgentProfitStatusPending, model.AgentProfitStatusSettled}).
		Select("COALESCE(SUM(retail_quota), 0)").
		Scan(&profitRetailSum).Error; err != nil {
		return 0, err
	}
	return max(int64(used), profitRetailSum), nil
}
