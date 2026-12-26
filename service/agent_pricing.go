package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

const agentPricingSnapshotContextKey = "agent_pricing_snapshot"

var (
	ErrAgentPriceInversion        = errors.New("retail price cannot be lower than wholesale price")
	ErrAgentFixedPriceUnsupported = errors.New("fixed_price rule is only supported for single fixed-price models")
	ErrAgentInvalidPriceRule      = errors.New("invalid agent price rule")
)

var (
	maxAgentRuleRatio      = decimal.NewFromInt(100)
	maxAgentRuleFixedPrice = decimal.NewFromInt(1000)
)

// AgentPricingSnapshot is frozen onto gin.Context during HandleGroupRatio and
// persisted into agent_profit_records on settlement.
type AgentPricingSnapshot struct {
	AgentID             int64           `json:"agent_id"`
	SubUserID           int             `json:"sub_user_id"`
	ModelName           string          `json:"model_name"`
	TemplateID          int64           `json:"template_id"`
	TemplateVersion     int64           `json:"template_version"`
	UpstreamGroupRatio  decimal.Decimal `json:"upstream_group_ratio"`
	WholesaleEffRatio   decimal.Decimal `json:"wholesale_eff_ratio"`
	RetailEffRatio      decimal.Decimal `json:"retail_eff_ratio"`
	WholesaleFinalRatio decimal.Decimal `json:"wholesale_final_ratio"`
	RetailFinalRatio    decimal.Decimal `json:"retail_final_ratio"`
	WholesaleRuleID     int64           `json:"wholesale_rule_id,omitempty"`
	WholesaleRuleType   string          `json:"wholesale_rule_type"`
	RetailRuleID        int64           `json:"retail_rule_id,omitempty"`
	RetailRuleType      string          `json:"retail_rule_type"`
	FloorApplied        bool            `json:"floor_applied,omitempty"`
}

type agentPricingBundle struct {
	agent          *model.Agent
	wholesaleRules map[string]*model.AgentPriceRule
	templates      map[int64]*model.AgentPricingTemplate
	retailRules    map[int64]map[string]*model.AgentPriceRule
	expiresAt      time.Time
}

const agentPricingCacheTTL = 30 * time.Second

var (
	agentPricingCacheMu sync.RWMutex
	agentPricingCache   = make(map[int64]*agentPricingBundle)
)

func InvalidateAgentPricingCache(_ context.Context) error {
	agentPricingCacheMu.Lock()
	clear(agentPricingCache)
	agentPricingCacheMu.Unlock()
	return nil
}

func SetAgentPricingSnapshot(c *gin.Context, snap *AgentPricingSnapshot) {
	if c == nil || snap == nil {
		return
	}
	c.Set(agentPricingSnapshotContextKey, snap)
}

func GetAgentPricingSnapshot(c *gin.Context) *AgentPricingSnapshot {
	if c == nil {
		return nil
	}
	if v, ok := c.Get(agentPricingSnapshotContextKey); ok {
		if snap, ok := v.(*AgentPricingSnapshot); ok && snap != nil {
			return snap
		}
	}
	return nil
}

// GetPlatformFixedBasePrice returns the 1.0x group-ratio USD per-call/per-image
// base price if and only if modelName uses single fixed-price billing (not token
// or multi-tier tiered_expr billing).
func GetPlatformFixedBasePrice(modelName string) (decimal.Decimal, bool) {
	modelName = strings.TrimSpace(modelName)
	if modelName == "" {
		return decimal.Zero, false
	}
	if billing_setting.GetBillingMode(modelName) == billing_setting.BillingModeTieredExpr {
		return decimal.Zero, false
	}
	price, ok := ratio_setting.GetModelPrice(modelName, false)
	if !ok || math.IsNaN(price) || math.IsInf(price, 0) || price <= 0 {
		return decimal.Zero, false
	}
	return decimal.NewFromFloat(price), true
}

func loadAgentPricingBundle(agentID int64) (*agentPricingBundle, error) {
	now := time.Now()
	agentPricingCacheMu.RLock()
	cached, ok := agentPricingCache[agentID]
	agentPricingCacheMu.RUnlock()
	if ok && cached != nil && now.Before(cached.expiresAt) {
		return cached, nil
	}
	agent, err := model.GetAgentByID(agentID)
	if err != nil {
		return nil, err
	}
	wRules, err := model.ListAgentPriceRules(model.AgentPriceScopeWholesale, agentID, 0)
	if err != nil {
		return nil, err
	}
	templates, err := model.ListAgentPricingTemplates(agentID)
	if err != nil {
		return nil, err
	}
	var allRetail []*model.AgentPriceRule
	if err := model.DB.Where("scope = ? AND agent_id = ?", model.AgentPriceScopeRetail, agentID).Find(&allRetail).Error; err != nil {
		return nil, err
	}

	bundle := &agentPricingBundle{
		agent:          agent,
		wholesaleRules: make(map[string]*model.AgentPriceRule, len(wRules)),
		templates:      make(map[int64]*model.AgentPricingTemplate, len(templates)),
		retailRules:    make(map[int64]map[string]*model.AgentPriceRule, len(templates)),
		expiresAt:      now.Add(agentPricingCacheTTL),
	}
	for _, r := range wRules {
		if r.Enabled != 0 {
			bundle.wholesaleRules[r.ModelName] = r
		}
	}
	for _, t := range templates {
		bundle.templates[t.ID] = t
	}
	for _, r := range allRetail {
		if r.Enabled == 0 {
			continue
		}
		if bundle.retailRules[r.TemplateID] == nil {
			bundle.retailRules[r.TemplateID] = make(map[string]*model.AgentPriceRule)
		}
		bundle.retailRules[r.TemplateID][r.ModelName] = r
	}

	agentPricingCacheMu.Lock()
	agentPricingCache[agentID] = bundle
	agentPricingCacheMu.Unlock()
	return bundle, nil
}

func findRuleForModel(rules map[string]*model.AgentPriceRule, modelName string) *model.AgentPriceRule {
	if len(rules) == 0 || modelName == "" {
		return nil
	}
	if r, ok := rules[modelName]; ok {
		return r
	}
	if canonical := ratio_setting.RoutingMatchModelName(modelName); canonical != "" {
		if r, ok := rules[canonical]; ok {
			return r
		}
	}
	return nil
}

func resolveWholesaleEffRatio(bundle *agentPricingBundle, modelName string) (eff decimal.Decimal, ruleID int64, ruleType string) {
	defaultRatio, err := bundle.agent.DefaultWholesaleRatio.Decimal()
	if err != nil || defaultRatio.LessThanOrEqual(decimal.Zero) {
		defaultRatio = decimal.NewFromInt(1)
	}
	rule := findRuleForModel(bundle.wholesaleRules, modelName)
	if rule == nil {
		return defaultRatio, 0, "default_wholesale_ratio"
	}
	val, err := rule.RuleValue.Decimal()
	if err != nil || val.LessThanOrEqual(decimal.Zero) {
		return defaultRatio, 0, "default_wholesale_ratio"
	}
	switch rule.RuleType {
	case model.AgentPriceRuleTypeFixedPrice:
		if basePrice, ok := GetPlatformFixedBasePrice(modelName); ok && basePrice.GreaterThan(decimal.Zero) {
			return val.DivRound(basePrice, 12), rule.ID, model.AgentPriceRuleTypeFixedPrice
		}
		// Fallback safely to default ratio if platform model changed away from fixed-price.
		return defaultRatio, 0, "default_wholesale_ratio"
	case model.AgentPriceRuleTypeRatio:
		return val, rule.ID, model.AgentPriceRuleTypeRatio
	default:
		return defaultRatio, 0, "default_wholesale_ratio"
	}
}

func resolveRetailEffRatio(bundle *agentPricingBundle, templateID int64, modelName string, wholesaleEff decimal.Decimal) (eff decimal.Decimal, tplID int64, tplVersion int64, ruleID int64, ruleType string, floorApplied bool) {
	if templateID <= 0 {
		templateID = bundle.agent.DefaultTemplateID
	}
	tpl := bundle.templates[templateID]
	if tpl == nil && bundle.agent.DefaultTemplateID > 0 {
		tpl = bundle.templates[bundle.agent.DefaultTemplateID]
	}
	markup := decimal.NewFromInt(1)
	if tpl != nil {
		tplID = tpl.ID
		tplVersion = tpl.Version
		if parsed, err := tpl.DefaultMarkupRatio.Decimal(); err == nil && parsed.GreaterThanOrEqual(decimal.NewFromInt(1)) {
			markup = parsed
		}
	}

	eff = wholesaleEff.Mul(markup)
	ruleType = "default_markup_ratio"

	if tplID > 0 {
		if rule := findRuleForModel(bundle.retailRules[tplID], modelName); rule != nil {
			if val, err := rule.RuleValue.Decimal(); err == nil && val.GreaterThan(decimal.Zero) {
				switch rule.RuleType {
				case model.AgentPriceRuleTypeFixedPrice:
					if basePrice, ok := GetPlatformFixedBasePrice(modelName); ok && basePrice.GreaterThan(decimal.Zero) {
						eff = val.DivRound(basePrice, 12)
						ruleID = rule.ID
						ruleType = model.AgentPriceRuleTypeFixedPrice
					}
				case model.AgentPriceRuleTypeRatio:
					eff = val
					ruleID = rule.ID
					ruleType = model.AgentPriceRuleTypeRatio
				}
			}
		}
	}

	// Runtime anti-inversion safety floor: R_eff >= W_eff always (profit >= 0).
	if eff.LessThan(wholesaleEff) {
		eff = wholesaleEff
		floorApplied = true
	}
	return eff, tplID, tplVersion, ruleID, ruleType, floorApplied
}

// ComputeAgentModelPricing computes stacked (W_final = G * W_eff, R_final = G * R_eff)
// per Spec #6.
func ComputeAgentModelPricing(agentID int64, templateID int64, subUserID int, modelName string, upstreamGroupRatio float64) (*AgentPricingSnapshot, error) {
	bundle, err := loadAgentPricingBundle(agentID)
	if err != nil {
		return nil, err
	}
	if math.IsNaN(upstreamGroupRatio) || math.IsInf(upstreamGroupRatio, 0) || upstreamGroupRatio < 0 {
		upstreamGroupRatio = 1.0
	}
	g := decimal.NewFromFloat(upstreamGroupRatio)
	wEff, wRuleID, wRuleType := resolveWholesaleEffRatio(bundle, modelName)
	rEff, tplID, tplVer, rRuleID, rRuleType, floorApplied := resolveRetailEffRatio(bundle, templateID, modelName, wEff)

	wFinal := g.Mul(wEff)
	rFinal := g.Mul(rEff)
	if rFinal.LessThan(wFinal) {
		rFinal = wFinal
		floorApplied = true
	}

	if floorApplied {
		common.SysError(common.LogText("agent pricing anti-inversion floor applied: agent_id=%d sub_user_id=%d model=%s wholesale_eff=%s",
			agentID, subUserID, modelName, wEff.StringFixed(6)))
	}

	return &AgentPricingSnapshot{
		AgentID:             agentID,
		SubUserID:           subUserID,
		ModelName:           modelName,
		TemplateID:          tplID,
		TemplateVersion:     tplVer,
		UpstreamGroupRatio:  g,
		WholesaleEffRatio:   wEff,
		RetailEffRatio:      rEff,
		WholesaleFinalRatio: wFinal,
		RetailFinalRatio:    rFinal,
		WholesaleRuleID:     wRuleID,
		WholesaleRuleType:   wRuleType,
		RetailRuleID:        rRuleID,
		RetailRuleType:      rRuleType,
		FloorApplied:        floorApplied,
	}, nil
}

// ResolveAgentPricing is the single FORK-MOUNT pricebook override inside
// relay/helper/price.go:HandleGroupRatio.
//   - Sub-user: applies R_final = G * R_eff and freezes AgentPricingSnapshot onto ctx.
//   - Agent self: applies W_final = G * W_eff (no sub-user profit record).
//   - Regular user: returns groupRatioInfo unchanged.
func ResolveAgentPricing(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, groupRatioInfo hosttypes.GroupRatioInfo) hosttypes.GroupRatioInfo {
	if !agent_setting.IsEnabled() || relayInfo == nil || relayInfo.UserId <= 0 {
		return groupRatioInfo
	}
	relayCtx := GetAgentRelayContext(ctx)
	if relayCtx == nil {
		var err error
		relayCtx, err = ResolveAgentRelayContextForUser(relayInfo.UserId)
		if err != nil || relayCtx == nil {
			return groupRatioInfo
		}
		SetAgentRelayContext(ctx, relayCtx)
	}
	if relayCtx.Agent == nil {
		return groupRatioInfo
	}

	modelName := relayInfo.GetBillingModelName()
	if modelName == "" {
		modelName = relayInfo.OriginModelName
	}
	upstreamG := groupRatioInfo.GroupRatio

	if relayCtx.IsAgentSelf {
		bundle, err := loadAgentPricingBundle(relayCtx.Agent.ID)
		if err != nil {
			return groupRatioInfo
		}
		g := decimal.NewFromFloat(upstreamG)
		wEff, _, _ := resolveWholesaleEffRatio(bundle, modelName)
		wFinal := g.Mul(wEff)
		if f := wFinal.InexactFloat64(); !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0 {
			groupRatioInfo.GroupRatio = f
		}
		return groupRatioInfo
	}

	if relayCtx.IsSubUser && relayCtx.SubUser != nil {
		snap, err := ComputeAgentModelPricing(relayCtx.Agent.ID, relayCtx.SubUser.PricingTemplateID, relayCtx.SubUser.UserID, modelName, upstreamG)
		if err != nil {
			return groupRatioInfo
		}
		SetAgentPricingSnapshot(ctx, snap)
		if f := snap.RetailFinalRatio.InexactFloat64(); !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0 {
			groupRatioInfo.GroupRatio = f
		}
	}
	return groupRatioInfo
}

type AgentPriceInversionWarning struct {
	TemplateID   int64  `json:"template_id"`
	TemplateName string `json:"template_name"`
	ModelName    string `json:"model_name"`
	WholesaleEff string `json:"wholesale_eff"`
	RetailEff    string `json:"retail_eff"`
}

// ValidateAndNormalizePriceRules validates bounds, fixed_price eligibility, and
// anti-inversion rules before saving wholesale or retail price rules.
func ValidateAndNormalizePriceRules(scope string, agentID int64, templateID int64, rules []model.AgentPriceRule) ([]model.AgentPriceRule, []AgentPriceInversionWarning, error) {
	bundle, err := loadAgentPricingBundle(agentID)
	if err != nil {
		return nil, nil, err
	}
	seen := make(map[string]struct{}, len(rules))
	normalized := make([]model.AgentPriceRule, 0, len(rules))

	for _, r := range rules {
		modelName := strings.TrimSpace(r.ModelName)
		if modelName == "" {
			return nil, nil, fmt.Errorf("%w: model_name is required", ErrAgentInvalidPriceRule)
		}
		if _, dup := seen[modelName]; dup {
			return nil, nil, fmt.Errorf("%w: duplicate rule for model %s", ErrAgentInvalidPriceRule, modelName)
		}
		seen[modelName] = struct{}{}

		val, err := r.RuleValue.Decimal()
		if err != nil || val.LessThanOrEqual(decimal.Zero) {
			return nil, nil, fmt.Errorf("%w: rule_value must be positive for %s", ErrAgentInvalidPriceRule, modelName)
		}
		switch r.RuleType {
		case model.AgentPriceRuleTypeRatio:
			if val.GreaterThan(maxAgentRuleRatio) {
				return nil, nil, fmt.Errorf("%w: ratio exceeds 100 for %s", ErrAgentInvalidPriceRule, modelName)
			}
		case model.AgentPriceRuleTypeFixedPrice:
			if val.GreaterThan(maxAgentRuleFixedPrice) {
				return nil, nil, fmt.Errorf("%w: fixed_price exceeds 1000 USD for %s", ErrAgentInvalidPriceRule, modelName)
			}
			if _, ok := GetPlatformFixedBasePrice(modelName); !ok {
				return nil, nil, fmt.Errorf("%w: %s", ErrAgentFixedPriceUnsupported, modelName)
			}
		default:
			return nil, nil, fmt.Errorf("%w: unsupported rule_type %s", ErrAgentInvalidPriceRule, r.RuleType)
		}

		// Retail config-time anti-inversion enforcement: R_eff >= W_eff strictly required.
		if scope == model.AgentPriceScopeRetail && r.Enabled != 0 {
			wEff, _, _ := resolveWholesaleEffRatio(bundle, modelName)
			var rEff decimal.Decimal
			if r.RuleType == model.AgentPriceRuleTypeFixedPrice {
				basePrice, _ := GetPlatformFixedBasePrice(modelName)
				rEff = val.DivRound(basePrice, 12)
			} else {
				rEff = val
			}
			if rEff.LessThan(wEff) {
				return nil, nil, fmt.Errorf("%w: model %s retail_eff=%s < wholesale_eff=%s",
					ErrAgentPriceInversion, modelName, rEff.StringFixed(6), wEff.StringFixed(6))
			}
		}

		r.ModelName = modelName
		r.RuleValue = model.FormatDecimalString(val)
		if r.Enabled != 0 {
			r.Enabled = 1
		}
		normalized = append(normalized, r)
	}

	// For wholesale updates, scan existing retail rules to surface inversion warnings.
	var warnings []AgentPriceInversionWarning
	if scope == model.AgentPriceScopeWholesale {
		nextWholesale := make(map[string]*model.AgentPriceRule, len(normalized))
		for i := range normalized {
			if normalized[i].Enabled != 0 {
				nextWholesale[normalized[i].ModelName] = &normalized[i]
			}
		}
		simBundle := &agentPricingBundle{
			agent:          bundle.agent,
			wholesaleRules: nextWholesale,
			templates:      bundle.templates,
			retailRules:    bundle.retailRules,
		}
		for tplID, ruleMap := range bundle.retailRules {
			tplName := ""
			if t := bundle.templates[tplID]; t != nil {
				tplName = t.Name
			}
			for modelName, rr := range ruleMap {
				wEff, _, _ := resolveWholesaleEffRatio(simBundle, modelName)
				val, err := rr.RuleValue.Decimal()
				if err != nil {
					continue
				}
				var rEff decimal.Decimal
				if rr.RuleType == model.AgentPriceRuleTypeFixedPrice {
					if bp, ok := GetPlatformFixedBasePrice(modelName); ok && bp.GreaterThan(decimal.Zero) {
						rEff = val.DivRound(bp, 12)
					} else {
						continue
					}
				} else {
					rEff = val
				}
				if rEff.LessThan(wEff) {
					warnings = append(warnings, AgentPriceInversionWarning{
						TemplateID:   tplID,
						TemplateName: tplName,
						ModelName:    modelName,
						WholesaleEff: wEff.StringFixed(6),
						RetailEff:    rEff.StringFixed(6),
					})
				}
			}
		}
	}

	return normalized, warnings, nil
}

// ApplyAgentPricingDisplay filters and transforms /api/pricing output for agent
// sub-users and anonymous visitors on agent subdomains so only allowed models &
// retail prices are exposed (never wholesale prices or unauthorized models).
func ApplyAgentPricingDisplay(c *gin.Context, pricing []model.Pricing, groupRatio map[string]float64, usableGroup map[string]string) ([]model.Pricing, map[string]float64, map[string]string) {
	if !agent_setting.IsEnabled() {
		return pricing, groupRatio, usableGroup
	}

	var agentID int64
	var templateID int64
	var allowedModels []string
	var modelRestricted bool
	var allowedGroups []string
	var groupRestricted bool

	userID := c.GetInt("id")
	if userID > 0 {
		relayCtx, _ := ResolveAgentRelayContextForUser(userID)
		if relayCtx != nil && relayCtx.IsSubUser && relayCtx.Agent != nil && relayCtx.SubUser != nil {
			agentID = relayCtx.Agent.ID
			templateID = relayCtx.SubUser.PricingTemplateID
			allowedModels = relayCtx.EffectiveAllowedModels
			modelRestricted = relayCtx.ModelRestricted
			allowedGroups = relayCtx.EffectiveAllowedGroups
			groupRestricted = relayCtx.GroupRestricted
		}
	}
	if agentID == 0 {
		domainCtx := GetAgentDomainContext(c)
		if domainCtx != nil && domainCtx.Kind == DomainKindAgent && domainCtx.Snapshot != nil {
			agentID = domainCtx.AgentID
			templateID = domainCtx.Snapshot.DefaultTemplateID
			allowedModels = domainCtx.Snapshot.AllowedModels
			modelRestricted = len(allowedModels) > 0
			allowedGroups = domainCtx.Snapshot.AllowedGroups
			groupRestricted = len(allowedGroups) > 0
		}
	}
	if agentID == 0 {
		return pricing, groupRatio, usableGroup
	}

	bundle, err := loadAgentPricingBundle(agentID)
	if err != nil {
		return pricing, groupRatio, usableGroup
	}

	if groupRestricted {
		nextUsable := make(map[string]string, len(usableGroup))
		nextGroupRatio := make(map[string]float64, len(groupRatio))
		nonAuto := 0
		for g, desc := range usableGroup {
			if g == "auto" {
				continue
			}
			if IsGroupAllowedByPolicy(allowedGroups, groupRestricted, g) {
				nextUsable[g] = desc
				nonAuto++
			}
		}
		if autoDesc, ok := usableGroup["auto"]; ok && nonAuto > 0 {
			nextUsable["auto"] = autoDesc
		}
		for g, r := range groupRatio {
			if IsGroupAllowedByPolicy(allowedGroups, groupRestricted, g) {
				nextGroupRatio[g] = r
			}
		}
		usableGroup = nextUsable
		groupRatio = nextGroupRatio
	}

	out := make([]model.Pricing, 0, len(pricing))
	for _, item := range pricing {
		if !IsModelAllowedByPolicy(allowedModels, modelRestricted, item.ModelName) {
			continue
		}
		if groupRestricted {
			keptGroups := make([]string, 0, len(item.EnableGroup))
			for _, g := range item.EnableGroup {
				if g == "all" || IsGroupAllowedByPolicy(allowedGroups, groupRestricted, g) {
					keptGroups = append(keptGroups, g)
				}
			}
			if len(keptGroups) == 0 {
				continue
			}
			item.EnableGroup = keptGroups
		}

		wEff, _, _ := resolveWholesaleEffRatio(bundle, item.ModelName)
		rEff, _, _, _, _, _ := resolveRetailEffRatio(bundle, templateID, item.ModelName, wEff)
		rMult := rEff.InexactFloat64()
		if !math.IsNaN(rMult) && !math.IsInf(rMult, 0) && rMult >= 0 {
			if item.BillingMode == billing_setting.BillingModeTieredExpr || item.BillingExpr != "" || len(item.BillingPluginVariants) > 0 {
				// P1-4: never expose raw unscaled platform tiered_expr base expressions to sub-users
				// or agent subdomain visitors; project retail-scaled effective pricing instead.
				applyRetailProjectionForTieredItem(&item, rEff)
			} else {
				if item.ModelPrice > 0 {
					item.ModelPrice = decimal.NewFromFloat(item.ModelPrice).Mul(rEff).Round(6).InexactFloat64()
				}
				if item.ModelRatio > 0 {
					item.ModelRatio = decimal.NewFromFloat(item.ModelRatio).Mul(rEff).Round(6).InexactFloat64()
				}
			}
		}
		out = append(out, item)
	}
	return out, groupRatio, usableGroup
}

func applyRetailProjectionForTieredItem(item *model.Pricing, rEff decimal.Decimal) {
	rawExpr := strings.TrimSpace(item.BillingExpr)
	if rawExpr != "" {
		if billingexpr.UsesFixedPricing(rawExpr) {
			if rawCost, _, err := billingexpr.RunExpr(rawExpr, billingexpr.TokenParams{P: 1, Len: 1}); err == nil && rawCost > 0 {
				baseUSD := decimal.NewFromFloat(rawCost).Div(decimal.NewFromInt(1_000_000))
				item.ModelPrice = baseUSD.Mul(rEff).Round(6).InexactFloat64()
				item.QuotaType = 1
			}
		} else {
			inCost, _, inErr := billingexpr.RunExpr(rawExpr, billingexpr.TokenParams{P: 1_000_000, C: 0, Len: 1_000_000})
			outCost, _, outErr := billingexpr.RunExpr(rawExpr, billingexpr.TokenParams{P: 0, C: 1_000_000, Len: 1_000_000})
			if inErr == nil && inCost > 0 {
				inUSDPerM := decimal.NewFromFloat(inCost).Div(decimal.NewFromInt(1_000_000))
				// ModelRatio = (USD per 1M input tokens) / 2.0 (at QuotaPerUnit = 500000).
				item.ModelRatio = inUSDPerM.Div(decimal.NewFromInt(2)).Mul(rEff).Round(6).InexactFloat64()
				item.QuotaType = 0
				if outErr == nil && outCost > 0 {
					item.CompletionRatio = decimal.NewFromFloat(outCost).Div(decimal.NewFromFloat(inCost)).Round(6).InexactFloat64()
				}
			}
		}
	} else {
		if item.ModelPrice > 0 {
			item.ModelPrice = decimal.NewFromFloat(item.ModelPrice).Mul(rEff).Round(6).InexactFloat64()
		}
		if item.ModelRatio > 0 {
			item.ModelRatio = decimal.NewFromFloat(item.ModelRatio).Mul(rEff).Round(6).InexactFloat64()
		}
	}
	// Strip raw platform expressions so wholesale/platform base prices cannot leak.
	item.BillingMode = ""
	item.BillingExpr = ""
	item.BillingPluginVariants = nil
}
