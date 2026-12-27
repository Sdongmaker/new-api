package controller

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

type agentSubAgentSummary struct {
	ID                      int64                `json:"id"`
	Code                    string               `json:"code"`
	UserID                  int                  `json:"user_id"`
	Username                string               `json:"username"`
	Name                    string               `json:"name"`
	BrandName               string               `json:"brand_name"`
	SubdomainPrefix         string               `json:"subdomain_prefix"`
	SubdomainURL            string               `json:"subdomain_url"`
	ContactInfo             string               `json:"contact_info"`
	LogoURL                 string               `json:"logo_url"`
	Level                   int                  `json:"level"`
	Status                  int                  `json:"status"`
	EffectiveStatus         int                  `json:"effective_status"`
	DefaultWholesaleRatio   model.DecimalString  `json:"default_wholesale_ratio"`
	AllowedModels           model.StringListJSON `json:"allowed_models"`
	AllowedGroups           model.StringListJSON `json:"allowed_groups"`
	DefaultSubUserGroup     string               `json:"default_sub_user_group"`
	MaxSubUsers             int                  `json:"max_sub_users"`
	AllowCreateSubAgent     int                  `json:"allow_create_sub_agent"`
	MaxSubAgents            int                  `json:"max_sub_agents"`
	AllowSelfRegister       int                  `json:"allow_self_register"`
	AllowSubOnlineTopUp     bool                 `json:"allow_sub_online_topup"`
	AllowSelfOnlineTopUp    bool                 `json:"allow_self_online_topup"`
	EnforceAPIHostIsolation int                  `json:"enforce_api_host_isolation"`
	WalletQuota             int64                `json:"wallet_quota"`
	MaxRecallableQuota      int64                `json:"max_recallable_quota"`
	DirectSubUserCount      int64                `json:"direct_sub_user_count"`
	DirectSubAgentCount     int64                `json:"direct_sub_agent_count"`
	SettledOverrideProfit   int64                `json:"settled_override_profit"`
	PendingOverrideProfit   int64                `json:"pending_override_profit"`
	Remark                  string               `json:"remark"`
	CreatedAt               int64                `json:"created_at"`
	UpdatedAt               int64                `json:"updated_at"`
}

type agentSubAgentUpdateResponse struct {
	agentSubAgentSummary
	HasDownstreamInversions bool                                 `json:"has_downstream_inversions"`
	InversionWarnings       []service.AgentPriceInversionWarning `json:"inversion_warnings"`
}

type agentCreateSubAgentRequest struct {
	Username                string   `json:"username"`
	Password                string   `json:"password"`
	Email                   string   `json:"email"`
	Name                    string   `json:"name"`
	BrandName               string   `json:"brand_name"`
	SubdomainPrefix         string   `json:"subdomain_prefix"`
	ContactInfo             string   `json:"contact_info"`
	LogoURL                 string   `json:"logo_url"`
	DefaultWholesaleRatio   string   `json:"default_wholesale_ratio"`
	AllowedModels           []string `json:"allowed_models"`
	AllowedGroups           []string `json:"allowed_groups"`
	DefaultSubUserGroup     string   `json:"default_sub_user_group"`
	MaxSubUsers             int      `json:"max_sub_users"`
	AllowCreateSubAgent     *int     `json:"allow_create_sub_agent"`
	MaxSubAgents            *int     `json:"max_sub_agents"`
	AllowSelfRegister       *int     `json:"allow_self_register"`
	AllowSubOnlineTopUp     *bool    `json:"allow_sub_online_topup"`
	AllowSelfOnlineTopUp    *bool    `json:"allow_self_online_topup"`
	EnforceAPIHostIsolation *int     `json:"enforce_api_host_isolation"`
	RegisterWelcomeQuota    int64    `json:"register_welcome_quota"`
	InitialTransferQuota    int64    `json:"initial_transfer_quota"`
	IdempotencyKey          string   `json:"idempotency_key"`
	Remark                  string   `json:"remark"`
}

type agentUpdateSubAgentRequest struct {
	Name                    *string   `json:"name"`
	BrandName               *string   `json:"brand_name"`
	SubdomainPrefix         *string   `json:"subdomain_prefix"`
	ContactInfo             *string   `json:"contact_info"`
	LogoURL                 *string   `json:"logo_url"`
	Status                  *int      `json:"status"`
	DefaultWholesaleRatio   *string   `json:"default_wholesale_ratio"`
	AllowedModels           *[]string `json:"allowed_models"`
	AllowedGroups           *[]string `json:"allowed_groups"`
	DefaultSubUserGroup     *string   `json:"default_sub_user_group"`
	MaxSubUsers             *int      `json:"max_sub_users"`
	AllowCreateSubAgent     *int      `json:"allow_create_sub_agent"`
	MaxSubAgents            *int      `json:"max_sub_agents"`
	AllowSubOnlineTopUp     *bool     `json:"allow_sub_online_topup"`
	AllowSelfOnlineTopUp    *bool     `json:"allow_self_online_topup"`
	EnforceAPIHostIsolation *int      `json:"enforce_api_host_isolation"`
	Remark                  *string   `json:"remark"`
}

func requireSubAgentCapableParent(c *gin.Context) (*model.Agent, bool) {
	agent, ok := middleware.GetAgentFromContext(c)
	if !ok {
		common.ApiErrorT(c, "Unauthorized")
		return nil, false
	}
	if agent.EffectiveLevel() >= model.AgentMaxLevel {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Level-3 agents cannot manage sub-agents"))
		return nil, false
	}
	return agent, true
}

func loadDirectChildAgent(c *gin.Context, parent *model.Agent) (*model.Agent, bool) {
	childID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || childID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return nil, false
	}
	child, err := model.GetAgentByID(childID)
	if err != nil {
		writeAgentModelError(c, err)
		return nil, false
	}
	if child.ParentAgentID != parent.ID {
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("Agent resource not found"))
		return nil, false
	}
	return child, true
}

func buildSubAgentSummary(child *model.Agent, stat model.AgentBatchStat, parentMetric model.AgentChildParentMetric) agentSubAgentSummary {
	effStatus := stat.EffectiveStatus
	if effStatus == 0 {
		effStatus = child.Status
	}
	positiveNet := max(int64(0), parentMetric.NetTransferredQuota)
	maxRecallable := min(max(int64(0), stat.WalletQuota), positiveNet)
	return agentSubAgentSummary{
		ID:                      child.ID,
		Code:                    child.Code,
		UserID:                  child.UserID,
		Username:                stat.Username,
		Name:                    child.Name,
		BrandName:               child.BrandName,
		SubdomainPrefix:         child.SubdomainPrefix,
		SubdomainURL:            "https://" + child.SubdomainPrefix + "." + agent_setting.RootDomain(),
		ContactInfo:             child.ContactInfo,
		LogoURL:                 child.LogoURL,
		Level:                   child.EffectiveLevel(),
		Status:                  child.Status,
		EffectiveStatus:         effStatus,
		DefaultWholesaleRatio:   child.DefaultWholesaleRatio,
		AllowedModels:           child.AllowedModels,
		AllowedGroups:           child.AllowedGroups,
		DefaultSubUserGroup:     child.DefaultSubUserGroup,
		MaxSubUsers:             child.MaxSubUsers,
		AllowCreateSubAgent:     child.AllowCreateSubAgent,
		MaxSubAgents:            child.MaxSubAgents,
		AllowSelfRegister:       child.AllowSelfRegister,
		AllowSubOnlineTopUp:     child.AllowsSubOnlineTopUp(),
		AllowSelfOnlineTopUp:    child.AllowsSelfOnlineTopUp(),
		EnforceAPIHostIsolation: child.EnforceAPIHostIsolation,
		WalletQuota:             stat.WalletQuota,
		MaxRecallableQuota:      maxRecallable,
		DirectSubUserCount:      stat.SubUserCount,
		DirectSubAgentCount:     stat.DirectSubAgentCount,
		SettledOverrideProfit:   parentMetric.SettledOverrideProfit,
		PendingOverrideProfit:   parentMetric.PendingOverrideProfit,
		Remark:                  child.Remark,
		CreatedAt:               child.CreatedAt,
		UpdatedAt:               child.UpdatedAt,
	}
}

func AgentListSubAgents(c *gin.Context) {
	parent, ok := requireSubAgentCapableParent(c)
	if !ok {
		return
	}
	pageInfo := common.GetPageQuery(c)
	status, _ := strconv.Atoi(c.Query("status"))
	children, total, err := model.ListAgents(model.AgentListFilter{
		Status:        status,
		Keyword:       c.Query("keyword"),
		ParentAgentID: parent.ID,
	}, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	stats := model.BatchGetAgentStats(children)
	parentMetrics := model.BatchGetChildAgentParentMetrics(parent.ID, children)
	items := make([]agentSubAgentSummary, 0, len(children))
	for _, child := range children {
		if child == nil {
			continue
		}
		items = append(items, buildSubAgentSummary(child, stats[child.ID], parentMetrics[child.ID]))
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(items)
	common.ApiSuccess(c, pageInfo)
}

func AgentCreateSubAgent(c *gin.Context) {
	parent, ok := requireSubAgentCapableParent(c)
	if !ok {
		return
	}
	if parent.AllowCreateSubAgent == 0 {
		writeAgentModelError(c, model.ErrAgentSubAgentCreationDisabled)
		return
	}
	var req agentCreateSubAgentRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	cleanLogo, err := service.ValidateAgentHTTPSURL(req.LogoURL, "Logo URL must be a valid HTTPS URL")
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}
	cleanName, err := service.ValidateAgentBrandName(req.Name)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}
	if cleanName == "" {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Agent name is required"))
		return
	}
	cleanBrand, err := service.ValidateAgentBrandName(req.BrandName)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}
	cleanContact, err := service.ValidateAgentContactInfo(req.ContactInfo)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}
	req.Name = cleanName
	var ratio decimal.Decimal
	ratioExplicit := false
	minRatio := decimal.RequireFromString("0.000001")
	maxRatio := decimal.NewFromInt(100)
	if s := strings.TrimSpace(req.DefaultWholesaleRatio); s != "" {
		parsed, parseErr := decimal.NewFromString(s)
		if parseErr != nil {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid wholesale ratio"))
			return
		}
		if parsed.LessThan(minRatio) || parsed.GreaterThan(maxRatio) {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Wholesale ratio must be between 0.000001 and 100"))
			return
		}
		ratio = parsed
		ratioExplicit = true
	}

	// Only L1 may grant sub-agent creation to L2; L3 is hard-locked to 0.
	allowCreateSubAgent := req.AllowCreateSubAgent
	maxSubAgents := req.MaxSubAgents
	if parent.EffectiveLevel()+1 >= model.AgentMaxLevel {
		zero := 0
		allowCreateSubAgent = &zero
		maxSubAgents = &zero
	}

	allowSelfReg := 1
	if req.AllowSelfRegister != nil {
		allowSelfReg = *req.AllowSelfRegister
	}
	enforceIsolation := 0
	if req.EnforceAPIHostIsolation != nil {
		enforceIsolation = *req.EnforceAPIHostIsolation
	}

	child, childUser, ledger, err := model.CreateChildAgentTx(model.CreateChildAgentParams{
		ParentAgentID:                 parent.ID,
		Username:                      req.Username,
		Password:                      req.Password,
		Email:                         req.Email,
		Name:                          req.Name,
		SubdomainPrefix:               req.SubdomainPrefix,
		BrandName:                     cleanBrand,
		LogoURL:                       cleanLogo,
		ContactInfo:                   cleanContact,
		DefaultWholesaleRatio:         ratio,
		DefaultWholesaleRatioExplicit: ratioExplicit,
		AllowedModels:                 req.AllowedModels,
		AllowedGroups:                 req.AllowedGroups,
		DefaultSubUserGroup:           req.DefaultSubUserGroup,
		AllowSelfRegister:             allowSelfReg,
		AllowSubOnlineTopUp:           req.AllowSubOnlineTopUp,
		AllowSelfOnlineTopUp:          req.AllowSelfOnlineTopUp,
		AllowCreateSubAgent:           allowCreateSubAgent,
		MaxSubAgents:                  maxSubAgents,
		EnforceAPIHostIsolation:       enforceIsolation,
		RegisterWelcomeQuota:          req.RegisterWelcomeQuota,
		MaxSubUsers:                   req.MaxSubUsers,
		InitialTransferQuota:          req.InitialTransferQuota,
		IdempotencyKey:                req.IdempotencyKey,
		Remark:                        req.Remark,
		OperatorUserID:                c.GetInt("id"),
		OperatorRole:                  "agent",
	})
	if err != nil {
		writeAgentModelError(c, err)
		return
	}
	_ = service.InvalidateAgentDomainCache(c.Request.Context())
	_ = service.InvalidateAgentPricingCache(c.Request.Context())

	model.RecordAgentAuditLog(c, model.RecordAgentAuditParams{
		AgentID:       parent.ID,
		ActorUserID:   c.GetInt("id"),
		ActorUsername: c.GetString("username"),
		ActorRole:     "agent",
		Action:        "sub_agent.create",
		TargetType:    "sub_agent",
		TargetID:      strconv.FormatInt(child.ID, 10),
		After:         buildAgentAuditSnapshot(child),
	})

	stats := model.BatchGetAgentStats([]*model.Agent{child})
	metrics := model.BatchGetChildAgentParentMetrics(parent.ID, []*model.Agent{child})
	summary := buildSubAgentSummary(child, stats[child.ID], metrics[child.ID])
	if childUser != nil {
		summary.Username = childUser.Username
		summary.WalletQuota = int64(childUser.Quota)
	}
	common.ApiSuccess(c, gin.H{
		"sub_agent": summary,
		"ledger":    ledger,
	})
}

func AgentUpdateSubAgent(c *gin.Context) {
	parent, ok := requireSubAgentCapableParent(c)
	if !ok {
		return
	}
	child, ok := loadDirectChildAgent(c, parent)
	if !ok {
		return
	}
	var req agentUpdateSubAgentRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	// Subdomain prefix is strictly Root-only after child creation.
	if req.SubdomainPrefix != nil && strings.ToLower(strings.TrimSpace(*req.SubdomainPrefix)) != child.SubdomainPrefix {
		writeAgentModelError(c, model.ErrAgentPrefixRootOnly)
		return
	}
	if req.LogoURL != nil {
		cleanLogo, err := service.ValidateAgentHTTPSURL(*req.LogoURL, "Logo URL must be a valid HTTPS URL")
		if err != nil {
			common.ApiErrorStatus(c, http.StatusBadRequest, err)
			return
		}
		req.LogoURL = &cleanLogo
	}
	if req.Name != nil {
		cleanName, err := service.ValidateAgentBrandName(*req.Name)
		if err != nil {
			common.ApiErrorStatus(c, http.StatusBadRequest, err)
			return
		}
		if cleanName == "" {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Agent name is required"))
			return
		}
		req.Name = &cleanName
	}
	if req.BrandName != nil {
		cleanBrand, err := service.ValidateAgentBrandName(*req.BrandName)
		if err != nil {
			common.ApiErrorStatus(c, http.StatusBadRequest, err)
			return
		}
		req.BrandName = &cleanBrand
	}
	if req.ContactInfo != nil {
		cleanContact, err := service.ValidateAgentContactInfo(*req.ContactInfo)
		if err != nil {
			common.ApiErrorStatus(c, http.StatusBadRequest, err)
			return
		}
		req.ContactInfo = &cleanContact
	}
	var ratioPtr *decimal.Decimal
	if req.DefaultWholesaleRatio != nil {
		parsed, err := decimal.NewFromString(strings.TrimSpace(*req.DefaultWholesaleRatio))
		if err != nil {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid wholesale ratio"))
			return
		}
		minRatio := decimal.RequireFromString("0.000001")
		maxRatio := decimal.NewFromInt(100)
		if parsed.LessThan(minRatio) || parsed.GreaterThan(maxRatio) {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Wholesale ratio must be between 0.000001 and 100"))
			return
		}
		ratioPtr = &parsed
	}

	before, after, _, err := model.UpdateAgentTxWithAffected(child.ID, model.UpdateAgentParams{
		Name:                    req.Name,
		Status:                  req.Status,
		BrandName:               req.BrandName,
		LogoURL:                 req.LogoURL,
		ContactInfo:             req.ContactInfo,
		DefaultWholesaleRatio:   ratioPtr,
		AllowedModels:           req.AllowedModels,
		AllowedGroups:           req.AllowedGroups,
		DefaultSubUserGroup:     req.DefaultSubUserGroup,
		MaxSubUsers:             req.MaxSubUsers,
		AllowCreateSubAgent:     req.AllowCreateSubAgent,
		MaxSubAgents:            req.MaxSubAgents,
		AllowSubOnlineTopUp:     req.AllowSubOnlineTopUp,
		AllowSelfOnlineTopUp:    req.AllowSelfOnlineTopUp,
		EnforceAPIHostIsolation: req.EnforceAPIHostIsolation,
		Remark:                  req.Remark,
		ParentGovernanceAgentID: parent.ID,
	})
	if err != nil {
		writeAgentModelError(c, err)
		return
	}
	_ = service.InvalidateAgentDomainCache(c.Request.Context())
	_ = service.InvalidateAgentPricingCache(c.Request.Context())

	// P0-1: return ONLY a boolean flag to parent agents; never expose child retail
	// templates, retail_eff, model names, or grandchild W3 rows as an extraction oracle.
	hasDownstreamInversions := false
	if ratioPtr != nil {
		rawWarnings, _ := service.DetectDownstreamInversions(after.ID, nil, nil)
		hasDownstreamInversions = len(rawWarnings) > 0
	}

	model.RecordAgentAuditLog(c, model.RecordAgentAuditParams{
		AgentID:       parent.ID,
		ActorUserID:   c.GetInt("id"),
		ActorUsername: c.GetString("username"),
		ActorRole:     "agent",
		Action:        "sub_agent.update",
		TargetType:    "sub_agent",
		TargetID:      strconv.FormatInt(child.ID, 10),
		Before:        buildAgentAuditSnapshot(before),
		After:         buildAgentAuditSnapshot(after),
	})

	stats := model.BatchGetAgentStats([]*model.Agent{after})
	metrics := model.BatchGetChildAgentParentMetrics(parent.ID, []*model.Agent{after})
	common.ApiSuccess(c, agentSubAgentUpdateResponse{
		agentSubAgentSummary:    buildSubAgentSummary(after, stats[after.ID], metrics[after.ID]),
		HasDownstreamInversions: hasDownstreamInversions,
		InversionWarnings:       []service.AgentPriceInversionWarning{},
	})
}

func AgentGetSubAgentWholesaleRules(c *gin.Context) {
	parent, ok := requireSubAgentCapableParent(c)
	if !ok {
		return
	}
	child, ok := loadDirectChildAgent(c, parent)
	if !ok {
		return
	}
	rules, err := model.ListAgentPriceRules(model.AgentPriceScopeWholesale, child.ID, 0)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	parentChain, chainErr := model.GetAgentAncestorChain(model.DB, parent.ID)
	if chainErr != nil || len(parentChain) == 0 {
		if chainErr == nil {
			chainErr = model.ErrAgentNotFound
		}
		writeAgentModelError(c, chainErr)
		return
	}
	parentFloor := model.ResolveEffectiveDefaultWholesaleRatio(parentChain)
	common.ApiSuccess(c, gin.H{
		"agent_id":                child.ID,
		"default_wholesale_ratio": child.DefaultWholesaleRatio,
		"parent_wholesale_ratio":  model.FormatDecimalString(parentFloor),
		"rules":                   rules,
	})
}

func AgentUpdateSubAgentWholesaleRules(c *gin.Context) {
	parent, ok := requireSubAgentCapableParent(c)
	if !ok {
		return
	}
	child, ok := loadDirectChildAgent(c, parent)
	if !ok {
		return
	}
	var req adminSaveWholesaleRulesRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}

	// Validate default_wholesale_ratio BEFORE mutating anything.
	var ratioPtr *decimal.Decimal
	if req.DefaultWholesaleRatio != nil {
		parsed, err := decimal.NewFromString(strings.TrimSpace(*req.DefaultWholesaleRatio))
		if err != nil {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid wholesale ratio"))
			return
		}
		minRatio := decimal.RequireFromString("0.000001")
		maxRatio := decimal.NewFromInt(100)
		if parsed.LessThan(minRatio) || parsed.GreaterThan(maxRatio) {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Wholesale ratio must be between 0.000001 and 100"))
			return
		}
		parentChain, chainErr := model.GetAgentAncestorChain(model.DB, parent.ID)
		if chainErr != nil {
			writeAgentModelError(c, chainErr)
			return
		}
		parentFloor := model.ResolveEffectiveDefaultWholesaleRatio(parentChain)
		if parsed.LessThan(parentFloor) {
			writeAgentModelError(c, model.ErrAgentWholesaleBelowParent)
			return
		}
		ratioPtr = &parsed
	}

	// Validate all per-model wholesale rules BEFORE mutating anything.
	normalized, _, err := service.ValidateAndNormalizePriceRules(model.AgentPriceScopeWholesale, child.ID, 0, toModelPriceRules(req.Rules))
	if err != nil {
		if errors.Is(err, service.ErrAgentPriceInversion) {
			c.JSON(http.StatusBadRequest, gin.H{
				"success": false,
				"code":    "AGENT_PRICE_INVERSION",
				"message": "Child wholesale price cannot be lower than parent wholesale price",
				"detail":  err.Error(),
			})
			return
		}
		writeAgentPricingError(c, err)
		return
	}

	latestDefault := child.DefaultWholesaleRatio
	if ratioPtr != nil {
		_, updatedChild, err := model.UpdateAgentTx(child.ID, model.UpdateAgentParams{DefaultWholesaleRatio: ratioPtr})
		if err != nil {
			writeAgentModelError(c, err)
			return
		}
		latestDefault = updatedChild.DefaultWholesaleRatio
		_ = service.InvalidateAgentDomainCache(c.Request.Context())
	}
	if err := model.ReplaceAgentPriceRulesTx(model.AgentPriceScopeWholesale, child.ID, 0, normalized, c.GetInt("id")); err != nil {
		writeAgentModelError(c, err)
		return
	}
	_ = service.InvalidateAgentPricingCache(c.Request.Context())

	// P0-1: expose strictly a boolean flag to parent agents (zero downstream pricing oracle).
	rawWarnings, _ := service.DetectDownstreamInversions(child.ID, nil, nil)
	hasDownstreamInversions := len(rawWarnings) > 0

	model.RecordAgentAuditLog(c, model.RecordAgentAuditParams{
		AgentID:       parent.ID,
		ActorUserID:   c.GetInt("id"),
		ActorUsername: c.GetString("username"),
		ActorRole:     "agent",
		Action:        "sub_agent.wholesale_update",
		TargetType:    "price_rule",
		TargetID:      strconv.FormatInt(child.ID, 10),
		After:         gin.H{"rule_count": len(normalized), "has_downstream_inversions": hasDownstreamInversions},
	})
	common.ApiSuccess(c, gin.H{
		"agent_id":                  child.ID,
		"default_wholesale_ratio":   latestDefault,
		"rules":                     normalized,
		"has_downstream_inversions": hasDownstreamInversions,
		"inversion_warnings":        []service.AgentPriceInversionWarning{},
	})
}

func AgentTransferToSubAgent(c *gin.Context) {
	handleAgentSubAgentQuotaMove(c, "transfer", "sub_agent.transfer")
}

func AgentRecallFromSubAgent(c *gin.Context) {
	handleAgentSubAgentQuotaMove(c, "recall", "sub_agent.recall")
}

func handleAgentSubAgentQuotaMove(c *gin.Context, action, auditAction string) {
	parent, ok := requireSubAgentCapableParent(c)
	if !ok {
		return
	}
	child, ok := loadDirectChildAgent(c, parent)
	if !ok {
		return
	}
	var req agentTransferQuotaRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	ledger, replayed, err := model.TransferParentChildAgentQuotaTx(
		parent.ID,
		child.ID,
		action,
		req.Amount,
		req.IdempotencyKey,
		c.GetInt("id"),
		req.Remark,
	)
	if err != nil {
		writeAgentModelError(c, err)
		return
	}
	if !replayed {
		model.RecordAgentAuditLog(c, model.RecordAgentAuditParams{
			AgentID:       parent.ID,
			ActorUserID:   c.GetInt("id"),
			ActorUsername: c.GetString("username"),
			ActorRole:     "agent",
			Action:        auditAction,
			TargetType:    "sub_agent",
			TargetID:      strconv.FormatInt(child.ID, 10),
			After:         ledger,
		})
	}
	common.ApiSuccess(c, gin.H{
		"ledger":   ledger,
		"replayed": replayed,
	})
}

func AgentGetSubAgentReconcile(c *gin.Context) {
	parent, ok := requireSubAgentCapableParent(c)
	if !ok {
		return
	}
	child, ok := loadDirectChildAgent(c, parent)
	if !ok {
		return
	}
	report, err := service.ReconcileAgent(child.ID)
	if err != nil {
		writeAgentModelError(c, err)
		return
	}
	common.ApiSuccess(c, report)
}
