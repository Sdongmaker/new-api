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
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

type agentPriceRuleInput struct {
	ModelName string `json:"model_name"`
	RuleType  string `json:"rule_type"`
	RuleValue string `json:"rule_value"`
	Enabled   *int   `json:"enabled"`
}

type adminSaveWholesaleRulesRequest struct {
	DefaultWholesaleRatio *string               `json:"default_wholesale_ratio"`
	Rules                 []agentPriceRuleInput `json:"rules"`
}

type agentPricingTemplateRequest struct {
	Name               string `json:"name"`
	Description        string `json:"description"`
	DefaultMarkupRatio string `json:"default_markup_ratio"`
	IsDefault          *bool  `json:"is_default"`
	Version            int64  `json:"version"`
}

type agentSaveTemplateRulesRequest struct {
	Rules []agentPriceRuleInput `json:"rules"`
}

type agentBatchBindTemplateRequest struct {
	SubUserIDs []int `json:"sub_user_ids"`
}

func toModelPriceRules(inputs []agentPriceRuleInput) []model.AgentPriceRule {
	out := make([]model.AgentPriceRule, 0, len(inputs))
	for _, in := range inputs {
		enabled := 1
		if in.Enabled != nil {
			enabled = *in.Enabled
		}
		out = append(out, model.AgentPriceRule{
			ModelName: in.ModelName,
			RuleType:  strings.TrimSpace(in.RuleType),
			RuleValue: model.DecimalString(strings.TrimSpace(in.RuleValue)),
			Enabled:   enabled,
		})
	}
	return out
}

func writeAgentPricingError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrAgentPriceInversion):
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"code":    "AGENT_PRICE_INVERSION",
			"message": "Retail price cannot be lower than wholesale price",
			"detail":  err.Error(),
		})
	case errors.Is(err, service.ErrAgentFixedPriceUnsupported):
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Fixed price rule is only supported for single fixed-price models"))
	case errors.Is(err, service.ErrAgentInvalidPriceRule):
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid price rule"))
	default:
		writeAgentModelError(c, err)
	}
}

func AdminGetAgentWholesaleRules(c *gin.Context) {
	agentID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || agentID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	agent, err := model.GetAgentByID(agentID)
	if err != nil {
		writeAgentModelError(c, err)
		return
	}
	rules, err := model.ListAgentPriceRules(model.AgentPriceScopeWholesale, agentID, 0)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"agent_id":                agent.ID,
		"default_wholesale_ratio": agent.DefaultWholesaleRatio,
		"rules":                   rules,
	})
}

func AdminUpdateAgentWholesaleRules(c *gin.Context) {
	agentID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || agentID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var req adminSaveWholesaleRulesRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if req.DefaultWholesaleRatio != nil {
		parsed, err := decimal.NewFromString(strings.TrimSpace(*req.DefaultWholesaleRatio))
		if err != nil {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid wholesale ratio"))
			return
		}
		if _, _, err := model.UpdateAgentTx(agentID, model.UpdateAgentParams{DefaultWholesaleRatio: &parsed}); err != nil {
			writeAgentModelError(c, err)
			return
		}
		_ = service.InvalidateAgentDomainCache(c.Request.Context())
		_ = service.InvalidateAgentPricingCache(c.Request.Context())
	}

	normalized, warnings, err := service.ValidateAndNormalizePriceRules(model.AgentPriceScopeWholesale, agentID, 0, toModelPriceRules(req.Rules))
	if err != nil {
		writeAgentPricingError(c, err)
		return
	}
	if err := model.ReplaceAgentPriceRulesTx(model.AgentPriceScopeWholesale, agentID, 0, normalized, c.GetInt("id")); err != nil {
		writeAgentModelError(c, err)
		return
	}
	_ = service.InvalidateAgentPricingCache(c.Request.Context())
	model.RecordAgentAuditLog(c, model.RecordAgentAuditParams{
		AgentID:       agentID,
		ActorUserID:   c.GetInt("id"),
		ActorUsername: c.GetString("username"),
		ActorRole:     roleNameForAudit(c.GetInt("role")),
		Action:        "pricing.wholesale_update",
		TargetType:    "price_rule",
		TargetID:      strconv.FormatInt(agentID, 10),
		After:         gin.H{"rule_count": len(normalized), "warnings": len(warnings)},
	})
	common.ApiSuccess(c, gin.H{
		"rules":              normalized,
		"inversion_warnings": warnings,
	})
}

func AgentGetPricingCatalog(c *gin.Context) {
	agent, ok := middleware.GetAgentFromContext(c)
	if !ok {
		common.ApiErrorT(c, "Unauthorized")
		return
	}
	pricing := model.GetPricing()
	type catalogItem struct {
		ModelName          string  `json:"model_name"`
		QuotaType          int     `json:"quota_type"`
		PlatformModelPrice float64 `json:"platform_model_price"`
		PlatformModelRatio float64 `json:"platform_model_ratio"`
		SupportsFixedPrice bool    `json:"supports_fixed_price"`
		WholesaleEffRatio  string  `json:"wholesale_eff_ratio"`
		WholesaleRuleType  string  `json:"wholesale_rule_type"`
	}
	items := make([]catalogItem, 0, len(pricing))
	for _, p := range pricing {
		if !service.IsModelAllowedByWhitelist(agent.AllowedModels, p.ModelName) {
			continue
		}
		_, supportsFixed := service.GetPlatformFixedBasePrice(p.ModelName)
		snap, err := service.ComputeAgentModelPricing(agent.ID, agent.DefaultTemplateID, 0, p.ModelName, 1.0)
		wEff := string(agent.DefaultWholesaleRatio)
		wType := "default_wholesale_ratio"
		if err == nil && snap != nil {
			wEff = snap.WholesaleEffRatio.StringFixed(6)
			wType = snap.WholesaleRuleType
		}
		items = append(items, catalogItem{
			ModelName:          p.ModelName,
			QuotaType:          p.QuotaType,
			PlatformModelPrice: p.ModelPrice,
			PlatformModelRatio: p.ModelRatio,
			SupportsFixedPrice: supportsFixed,
			WholesaleEffRatio:  wEff,
			WholesaleRuleType:  wType,
		})
	}
	common.ApiSuccess(c, gin.H{
		"default_wholesale_ratio": agent.DefaultWholesaleRatio,
		"items":                   items,
	})
}

func AgentListPricingTemplates(c *gin.Context) {
	agent, ok := middleware.GetAgentFromContext(c)
	if !ok {
		common.ApiErrorT(c, "Unauthorized")
		return
	}
	templates, err := model.ListAgentPricingTemplates(agent.ID)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	bindings, _ := model.CountAgentTemplateBindings(agent.ID)
	type templateItem struct {
		*model.AgentPricingTemplate
		BoundSubUsers int64 `json:"bound_sub_users"`
		RuleCount     int64 `json:"rule_count"`
	}
	items := make([]templateItem, 0, len(templates))
	for _, tpl := range templates {
		var ruleCnt int64
		_ = model.DB.Model(&model.AgentPriceRule{}).
			Where("scope = ? AND agent_id = ? AND template_id = ?", model.AgentPriceScopeRetail, agent.ID, tpl.ID).
			Count(&ruleCnt).Error
		items = append(items, templateItem{
			AgentPricingTemplate: tpl,
			BoundSubUsers:        bindings[tpl.ID],
			RuleCount:            ruleCnt,
		})
	}
	common.ApiSuccess(c, items)
}

func AgentCreatePricingTemplate(c *gin.Context) {
	agent, ok := middleware.GetAgentFromContext(c)
	if !ok {
		common.ApiErrorT(c, "Unauthorized")
		return
	}
	var req agentPricingTemplateRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	markup, err := decimal.NewFromString(strings.TrimSpace(req.DefaultMarkupRatio))
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid default markup ratio"))
		return
	}
	isDefault := req.IsDefault != nil && *req.IsDefault
	tpl, err := model.CreateAgentPricingTemplateTx(agent.ID, req.Name, req.Description, markup, isDefault)
	if err != nil {
		writeAgentModelError(c, err)
		return
	}
	_ = service.InvalidateAgentPricingCache(c.Request.Context())
	if isDefault {
		_ = service.InvalidateAgentDomainCache(c.Request.Context())
	}
	model.RecordAgentAuditLog(c, model.RecordAgentAuditParams{
		AgentID:       agent.ID,
		ActorUserID:   c.GetInt("id"),
		ActorUsername: c.GetString("username"),
		ActorRole:     "agent",
		Action:        "pricing.template_create",
		TargetType:    "pricing_template",
		TargetID:      strconv.FormatInt(tpl.ID, 10),
		After:         tpl,
	})
	common.ApiSuccess(c, tpl)
}

func AgentUpdatePricingTemplate(c *gin.Context) {
	agent, ok := middleware.GetAgentFromContext(c)
	if !ok {
		common.ApiErrorT(c, "Unauthorized")
		return
	}
	tplID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || tplID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var req agentPricingTemplateRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	markup, err := decimal.NewFromString(strings.TrimSpace(req.DefaultMarkupRatio))
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid default markup ratio"))
		return
	}
	tpl, err := model.UpdateAgentPricingTemplateTx(agent.ID, tplID, req.Name, req.Description, markup, req.IsDefault, req.Version)
	if err != nil {
		writeAgentModelError(c, err)
		return
	}
	_ = service.InvalidateAgentPricingCache(c.Request.Context())
	if req.IsDefault != nil && *req.IsDefault {
		_ = service.InvalidateAgentDomainCache(c.Request.Context())
	}
	model.RecordAgentAuditLog(c, model.RecordAgentAuditParams{
		AgentID:       agent.ID,
		ActorUserID:   c.GetInt("id"),
		ActorUsername: c.GetString("username"),
		ActorRole:     "agent",
		Action:        "pricing.template_update",
		TargetType:    "pricing_template",
		TargetID:      strconv.FormatInt(tpl.ID, 10),
		After:         tpl,
	})
	common.ApiSuccess(c, tpl)
}

func AgentDeletePricingTemplate(c *gin.Context) {
	agent, ok := middleware.GetAgentFromContext(c)
	if !ok {
		common.ApiErrorT(c, "Unauthorized")
		return
	}
	tplID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || tplID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if err := model.DeleteAgentPricingTemplateTx(agent.ID, tplID); err != nil {
		writeAgentModelError(c, err)
		return
	}
	_ = service.InvalidateAgentPricingCache(c.Request.Context())
	model.RecordAgentAuditLog(c, model.RecordAgentAuditParams{
		AgentID:       agent.ID,
		ActorUserID:   c.GetInt("id"),
		ActorUsername: c.GetString("username"),
		ActorRole:     "agent",
		Action:        "pricing.template_delete",
		TargetType:    "pricing_template",
		TargetID:      strconv.FormatInt(tplID, 10),
	})
	common.ApiSuccess(c, gin.H{"deleted": true})
}

func AgentGetPricingTemplateRules(c *gin.Context) {
	agent, ok := middleware.GetAgentFromContext(c)
	if !ok {
		common.ApiErrorT(c, "Unauthorized")
		return
	}
	tplID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || tplID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	tpl, err := model.GetAgentPricingTemplate(agent.ID, tplID)
	if err != nil {
		writeAgentModelError(c, err)
		return
	}
	rules, err := model.ListAgentPriceRules(model.AgentPriceScopeRetail, agent.ID, tplID)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"template": tpl,
		"rules":    rules,
	})
}

func AgentUpdatePricingTemplateRules(c *gin.Context) {
	agent, ok := middleware.GetAgentFromContext(c)
	if !ok {
		common.ApiErrorT(c, "Unauthorized")
		return
	}
	tplID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || tplID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if _, err := model.GetAgentPricingTemplate(agent.ID, tplID); err != nil {
		writeAgentModelError(c, err)
		return
	}
	var req agentSaveTemplateRulesRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	normalized, _, err := service.ValidateAndNormalizePriceRules(model.AgentPriceScopeRetail, agent.ID, tplID, toModelPriceRules(req.Rules))
	if err != nil {
		writeAgentPricingError(c, err)
		return
	}
	if err := model.ReplaceAgentPriceRulesTx(model.AgentPriceScopeRetail, agent.ID, tplID, normalized, c.GetInt("id")); err != nil {
		writeAgentModelError(c, err)
		return
	}
	_ = service.InvalidateAgentPricingCache(c.Request.Context())
	model.RecordAgentAuditLog(c, model.RecordAgentAuditParams{
		AgentID:       agent.ID,
		ActorUserID:   c.GetInt("id"),
		ActorUsername: c.GetString("username"),
		ActorRole:     "agent",
		Action:        "pricing.update",
		TargetType:    "price_rule",
		TargetID:      strconv.FormatInt(tplID, 10),
		After:         gin.H{"template_id": tplID, "rule_count": len(normalized)},
	})
	common.ApiSuccess(c, gin.H{"rules": normalized})
}

func AgentBatchBindPricingTemplate(c *gin.Context) {
	agent, ok := middleware.GetAgentFromContext(c)
	if !ok {
		common.ApiErrorT(c, "Unauthorized")
		return
	}
	tplID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || tplID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var req agentBatchBindTemplateRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	affected, err := model.BatchBindSubUsersToTemplateTx(agent.ID, tplID, req.SubUserIDs)
	if err != nil {
		writeAgentModelError(c, err)
		return
	}
	model.RecordAgentAuditLog(c, model.RecordAgentAuditParams{
		AgentID:       agent.ID,
		ActorUserID:   c.GetInt("id"),
		ActorUsername: c.GetString("username"),
		ActorRole:     "agent",
		Action:        "pricing.batch_bind",
		TargetType:    "pricing_template",
		TargetID:      strconv.FormatInt(tplID, 10),
		After:         gin.H{"affected": affected, "sub_user_ids": req.SubUserIDs},
	})
	common.ApiSuccess(c, gin.H{"affected": affected})
}
