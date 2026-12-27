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

const (
	agentPricingSnapshotContextKey      = "agent_pricing_snapshot"
	agentPricingChainSnapshotContextKey = "agent_pricing_chain_snapshot"
)

func init() {
	model.OnAgentPricingChanged = func() {
		_ = InvalidateAgentPricingCache(context.Background())
	}
}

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

// AgentPricingHopSnapshot is the isolated per-hop pricing snapshot persisted
// into agent_profit_records.pricing_snapshot. It NEVER embeds ancestor
// wholesale ratios (P0-5 privacy boundary).
type AgentPricingHopSnapshot struct {
	AgentID             int64           `json:"agent_id"`
	BeneficiaryLevel    int             `json:"beneficiary_level"`
	SourceAgentID       int64           `json:"source_agent_id"`
	ChildAgentID        int64           `json:"child_agent_id,omitempty"`
	SubUserID           int             `json:"sub_user_id"`
	ConsumeSource       string          `json:"consume_source"`
	IsLeafHop           bool            `json:"is_leaf_hop"`
	ModelName           string          `json:"model_name"`
	TemplateID          int64           `json:"template_id,omitempty"`
	TemplateVersion     int64           `json:"template_version,omitempty"`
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

// AgentPricingChainSnapshot holds the full multi-hop pricing resolution frozen
// onto gin.Context during HandleGroupRatio. Each hop in Hops is serialized
// individually into its own agent_profit_records row.
type AgentPricingChainSnapshot struct {
	ConsumerUserID     int                       `json:"consumer_user_id"`
	SourceAgentID      int64                     `json:"source_agent_id"`
	ConsumeSource      string                    `json:"consume_source"`
	ModelName          string                    `json:"model_name"`
	UpstreamGroupRatio decimal.Decimal           `json:"upstream_group_ratio"`
	BilledEffRatio     decimal.Decimal           `json:"billed_eff_ratio"`
	BilledFinalRatio   decimal.Decimal           `json:"billed_final_ratio"`
	Hops               []AgentPricingHopSnapshot `json:"hops"`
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

func SetAgentPricingChainSnapshot(c *gin.Context, snap *AgentPricingChainSnapshot) {
	if c == nil || snap == nil {
		return
	}
	c.Set(agentPricingChainSnapshotContextKey, snap)
}

func GetAgentPricingChainSnapshot(c *gin.Context) *AgentPricingChainSnapshot {
	if c == nil {
		return nil
	}
	if v, ok := c.Get(agentPricingChainSnapshotContextKey); ok {
		if snap, ok := v.(*AgentPricingChainSnapshot); ok && snap != nil {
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

// ResolveAgentPricingChain computes the runtime monotonic floor chain across
// [L1], [L1, L2], or [L1, L2, L3] for both sub-user consumption and L2/L3 agent
// self-consumption:
//
//	W1_eff = raw(L1)
//	W2_eff = max(raw(L2), W1_eff)
//	W3_eff = max(raw(L3), W2_eff)
//	R_eff  = max(rawRetail(leaf), W_leaf_eff)   (for sub-users)
//
// Each returned hop in Hops is strictly isolated and contains ONLY that hop's
// own buy/sell ratios (never embedding ancestor W1/W2 into downstream hops).
func ResolveAgentPricingChain(chain []*model.Agent, leafTemplateID int64, consumerUserID int, modelName string, groupRatio decimal.Decimal, isAgentSelf bool) (*AgentPricingChainSnapshot, error) {
	return resolveAgentPricingChain(chain, leafTemplateID, consumerUserID, modelName, groupRatio, isAgentSelf, true)
}

// ResolveAgentPricingChainSilent evaluates the same runtime monotonic pricing
// chain without emitting SysError log lines, suitable for read-only catalog and
// pricing display loops (P2-3).
func ResolveAgentPricingChainSilent(chain []*model.Agent, leafTemplateID int64, consumerUserID int, modelName string, groupRatio decimal.Decimal, isAgentSelf bool) (*AgentPricingChainSnapshot, error) {
	return resolveAgentPricingChain(chain, leafTemplateID, consumerUserID, modelName, groupRatio, isAgentSelf, false)
}

func resolveAgentPricingChain(chain []*model.Agent, leafTemplateID int64, consumerUserID int, modelName string, groupRatio decimal.Decimal, isAgentSelf bool, logFloor bool) (*AgentPricingChainSnapshot, error) {
	if len(chain) == 0 {
		return nil, model.ErrAgentNotFound
	}
	if groupRatio.LessThan(decimal.Zero) {
		groupRatio = decimal.NewFromInt(1)
	}

	k := len(chain)
	bundles := make([]*agentPricingBundle, k)
	wEffs := make([]decimal.Decimal, k)
	wRuleIDs := make([]int64, k)
	wRuleTypes := make([]string, k)
	wFloors := make([]bool, k)

	for i, ag := range chain {
		if ag == nil {
			return nil, model.ErrAgentNotFound
		}
		b, err := loadAgentPricingBundle(ag.ID)
		if err != nil {
			return nil, err
		}
		bundles[i] = b
		rawW, ruleID, ruleType := resolveWholesaleEffRatio(b, modelName)
		if i > 0 && rawW.LessThan(wEffs[i-1]) {
			wEffs[i] = wEffs[i-1]
			wRuleIDs[i] = ruleID
			wRuleTypes[i] = ruleType
			wFloors[i] = true
			if logFloor {
				common.SysError(common.LogText("agent multi-hop wholesale floor applied: agent_id=%d level=%d model=%s raw_w=%s floor_w=%s",
					ag.ID, ag.EffectiveLevel(), modelName, rawW.StringFixed(6), wEffs[i-1].StringFixed(6)))
			}
		} else {
			wEffs[i] = rawW
			wRuleIDs[i] = ruleID
			wRuleTypes[i] = ruleType
		}
	}

	leaf := chain[k-1]
	if isAgentSelf {
		billedEff := wEffs[k-1]
		billedFinal := groupRatio.Mul(billedEff)
		var hops []AgentPricingHopSnapshot
		if k > 1 {
			hops = make([]AgentPricingHopSnapshot, 0, k-1)
			for i := range k - 1 {
				wFinal := groupRatio.Mul(wEffs[i])
				rFinal := groupRatio.Mul(wEffs[i+1])
				if rFinal.LessThan(wFinal) {
					rFinal = wFinal
				}
				hops = append(hops, AgentPricingHopSnapshot{
					AgentID:             chain[i].ID,
					BeneficiaryLevel:    chain[i].EffectiveLevel(),
					SourceAgentID:       leaf.ID,
					ChildAgentID:        chain[i+1].ID,
					SubUserID:           consumerUserID,
					ConsumeSource:       model.AgentConsumeSourceAgentSelf,
					IsLeafHop:           false,
					ModelName:           modelName,
					UpstreamGroupRatio:  groupRatio,
					WholesaleEffRatio:   wEffs[i],
					RetailEffRatio:      wEffs[i+1],
					WholesaleFinalRatio: wFinal,
					RetailFinalRatio:    rFinal,
					WholesaleRuleID:     wRuleIDs[i],
					WholesaleRuleType:   wRuleTypes[i],
					RetailRuleID:        wRuleIDs[i+1],
					RetailRuleType:      wRuleTypes[i+1],
					FloorApplied:        wFloors[i] || wFloors[i+1],
				})
			}
		}
		return &AgentPricingChainSnapshot{
			ConsumerUserID:     consumerUserID,
			SourceAgentID:      leaf.ID,
			ConsumeSource:      model.AgentConsumeSourceAgentSelf,
			ModelName:          modelName,
			UpstreamGroupRatio: groupRatio,
			BilledEffRatio:     billedEff,
			BilledFinalRatio:   billedFinal,
			Hops:               hops,
		}, nil
	}

	// Sub-user consumption under leaf agent chain[k-1].
	rEff, tplID, tplVer, rRuleID, rRuleType, rFloor := resolveRetailEffRatio(bundles[k-1], leafTemplateID, modelName, wEffs[k-1])
	if rFloor && logFloor {
		common.SysError(common.LogText("agent pricing anti-inversion floor applied: agent_id=%d sub_user_id=%d model=%s wholesale_eff=%s",
			leaf.ID, consumerUserID, modelName, wEffs[k-1].StringFixed(6)))
	}
	billedFinal := groupRatio.Mul(rEff)
	hops := make([]AgentPricingHopSnapshot, 0, k)
	for i := range k - 1 {
		wFinal := groupRatio.Mul(wEffs[i])
		rFinal := groupRatio.Mul(wEffs[i+1])
		if rFinal.LessThan(wFinal) {
			rFinal = wFinal
		}
		hops = append(hops, AgentPricingHopSnapshot{
			AgentID:             chain[i].ID,
			BeneficiaryLevel:    chain[i].EffectiveLevel(),
			SourceAgentID:       leaf.ID,
			ChildAgentID:        chain[i+1].ID,
			SubUserID:           consumerUserID,
			ConsumeSource:       model.AgentConsumeSourceSubUser,
			IsLeafHop:           false,
			ModelName:           modelName,
			UpstreamGroupRatio:  groupRatio,
			WholesaleEffRatio:   wEffs[i],
			RetailEffRatio:      wEffs[i+1],
			WholesaleFinalRatio: wFinal,
			RetailFinalRatio:    rFinal,
			WholesaleRuleID:     wRuleIDs[i],
			WholesaleRuleType:   wRuleTypes[i],
			RetailRuleID:        wRuleIDs[i+1],
			RetailRuleType:      wRuleTypes[i+1],
			FloorApplied:        wFloors[i] || wFloors[i+1],
		})
	}
	leafWFinal := groupRatio.Mul(wEffs[k-1])
	leafRFinal := billedFinal
	if leafRFinal.LessThan(leafWFinal) {
		leafRFinal = leafWFinal
		rFloor = true
	}
	hops = append(hops, AgentPricingHopSnapshot{
		AgentID:             leaf.ID,
		BeneficiaryLevel:    leaf.EffectiveLevel(),
		SourceAgentID:       leaf.ID,
		ChildAgentID:        0,
		SubUserID:           consumerUserID,
		ConsumeSource:       model.AgentConsumeSourceSubUser,
		IsLeafHop:           true,
		ModelName:           modelName,
		TemplateID:          tplID,
		TemplateVersion:     tplVer,
		UpstreamGroupRatio:  groupRatio,
		WholesaleEffRatio:   wEffs[k-1],
		RetailEffRatio:      rEff,
		WholesaleFinalRatio: leafWFinal,
		RetailFinalRatio:    leafRFinal,
		WholesaleRuleID:     wRuleIDs[k-1],
		WholesaleRuleType:   wRuleTypes[k-1],
		RetailRuleID:        rRuleID,
		RetailRuleType:      rRuleType,
		FloorApplied:        wFloors[k-1] || rFloor,
	})

	return &AgentPricingChainSnapshot{
		ConsumerUserID:     consumerUserID,
		SourceAgentID:      leaf.ID,
		ConsumeSource:      model.AgentConsumeSourceSubUser,
		ModelName:          modelName,
		UpstreamGroupRatio: groupRatio,
		BilledEffRatio:     rEff,
		BilledFinalRatio:   leafRFinal,
		Hops:               hops,
	}, nil
}

func leafHopToLegacySnapshot(hop AgentPricingHopSnapshot) *AgentPricingSnapshot {
	return &AgentPricingSnapshot{
		AgentID:             hop.AgentID,
		SubUserID:           hop.SubUserID,
		ModelName:           hop.ModelName,
		TemplateID:          hop.TemplateID,
		TemplateVersion:     hop.TemplateVersion,
		UpstreamGroupRatio:  hop.UpstreamGroupRatio,
		WholesaleEffRatio:   hop.WholesaleEffRatio,
		RetailEffRatio:      hop.RetailEffRatio,
		WholesaleFinalRatio: hop.WholesaleFinalRatio,
		RetailFinalRatio:    hop.RetailFinalRatio,
		WholesaleRuleID:     hop.WholesaleRuleID,
		WholesaleRuleType:   hop.WholesaleRuleType,
		RetailRuleID:        hop.RetailRuleID,
		RetailRuleType:      hop.RetailRuleType,
		FloorApplied:        hop.FloorApplied,
	}
}

// ComputeAgentModelPricing computes stacked (W_final = G * W_eff, R_final = G * R_eff)
// across the full ancestor chain for leaf agentID and returns its leaf hop snapshot.
func ComputeAgentModelPricing(agentID int64, templateID int64, subUserID int, modelName string, upstreamGroupRatio float64) (*AgentPricingSnapshot, error) {
	chain, err := model.GetAgentAncestorChain(model.DB, agentID)
	if err != nil {
		return nil, err
	}
	if math.IsNaN(upstreamGroupRatio) || math.IsInf(upstreamGroupRatio, 0) || upstreamGroupRatio < 0 {
		upstreamGroupRatio = 1.0
	}
	chainSnap, err := ResolveAgentPricingChain(chain, templateID, subUserID, modelName, decimal.NewFromFloat(upstreamGroupRatio), false)
	if err != nil {
		return nil, err
	}
	if len(chainSnap.Hops) == 0 {
		return nil, model.ErrAgentNotFound
	}
	return leafHopToLegacySnapshot(chainSnap.Hops[len(chainSnap.Hops)-1]), nil
}

// ResolveAgentPricing is the single FORK-MOUNT pricebook override inside
// relay/helper/price.go:HandleGroupRatio.
//   - Sub-user: applies R_leaf_final = G * R_leaf_eff and freezes multi-hop AgentPricingChainSnapshot.
//   - L2/L3 agent self: applies W_self_final = G * W_self_eff and freezes 1..2 upstream override hops.
//   - L1 agent self: applies W1_final = G * W1_eff (0 profit hops).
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

	chain := relayCtx.AncestorChain
	if len(chain) == 0 {
		var err error
		chain, err = model.GetAgentAncestorChain(model.DB, relayCtx.Agent.ID)
		if err != nil || len(chain) == 0 {
			return groupRatioInfo
		}
		relayCtx.AncestorChain = chain
	}

	modelName := relayInfo.GetBillingModelName()
	if modelName == "" {
		modelName = relayInfo.OriginModelName
	}
	upstreamG := groupRatioInfo.GroupRatio
	if math.IsNaN(upstreamG) || math.IsInf(upstreamG, 0) || upstreamG < 0 {
		upstreamG = 1.0
	}
	g := decimal.NewFromFloat(upstreamG)

	var templateID int64
	if relayCtx.IsSubUser && relayCtx.SubUser != nil {
		templateID = relayCtx.SubUser.PricingTemplateID
	}

	chainSnap, err := ResolveAgentPricingChain(chain, templateID, relayInfo.UserId, modelName, g, relayCtx.IsAgentSelf)
	if err != nil || chainSnap == nil {
		return groupRatioInfo
	}

	if len(chainSnap.Hops) > 0 {
		SetAgentPricingChainSnapshot(ctx, chainSnap)
		if !relayCtx.IsAgentSelf {
			SetAgentPricingSnapshot(ctx, leafHopToLegacySnapshot(chainSnap.Hops[len(chainSnap.Hops)-1]))
		}
	}
	if f := chainSnap.BilledFinalRatio.InexactFloat64(); !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0 {
		groupRatioInfo.GroupRatio = f
	}
	return groupRatioInfo
}

type AgentPriceInversionWarning struct {
	TemplateID     int64  `json:"template_id,omitempty"`
	TemplateName   string `json:"template_name,omitempty"`
	ChildAgentID   int64  `json:"child_agent_id,omitempty"`
	ChildAgentName string `json:"child_agent_name,omitempty"`
	ModelName      string `json:"model_name"`
	WholesaleEff   string `json:"wholesale_eff"`
	RetailEff      string `json:"retail_eff"`
}

func resolveChainEffectiveWholesaleForModel(chain []*model.Agent, modelName string, overrideAgentID int64, overrideDefault *decimal.Decimal, overrideRules map[string]*model.AgentPriceRule) (decimal.Decimal, error) {
	var eff decimal.Decimal
	for i, ag := range chain {
		b, err := loadAgentPricingBundle(ag.ID)
		if err != nil {
			return decimal.Zero, err
		}
		activeBundle := b
		if ag.ID == overrideAgentID && (overrideDefault != nil || overrideRules != nil) {
			agCopy := *b.agent
			if overrideDefault != nil {
				agCopy.DefaultWholesaleRatio = model.FormatDecimalString(*overrideDefault)
			}
			rules := b.wholesaleRules
			if overrideRules != nil {
				rules = overrideRules
			}
			activeBundle = &agentPricingBundle{
				agent:          &agCopy,
				wholesaleRules: rules,
				templates:      b.templates,
				retailRules:    b.retailRules,
			}
		}
		rawW, _, _ := resolveWholesaleEffRatio(activeBundle, modelName)
		if i == 0 || rawW.GreaterThan(eff) {
			eff = rawW
		}
	}
	return eff, nil
}

// DetectDownstreamInversions scans agentID's own retail templates AND its direct
// child agents' wholesale ratios/rules against a proposed upward wholesale update
// so Root/L1/L2 receive non-blocking warnings without leaking grandchild details.
func DetectDownstreamInversions(agentID int64, overrideDefaultWholesale *decimal.Decimal, overrideWholesaleRules []model.AgentPriceRule) ([]AgentPriceInversionWarning, error) {
	chain, err := model.GetAgentAncestorChain(model.DB, agentID)
	if err != nil {
		return nil, err
	}
	bundle, err := loadAgentPricingBundle(agentID)
	if err != nil {
		return nil, err
	}

	var overrideRuleMap map[string]*model.AgentPriceRule
	if overrideWholesaleRules != nil {
		overrideRuleMap = make(map[string]*model.AgentPriceRule, len(overrideWholesaleRules))
		for i := range overrideWholesaleRules {
			if overrideWholesaleRules[i].Enabled != 0 {
				r := overrideWholesaleRules[i]
				overrideRuleMap[r.ModelName] = &r
			}
		}
	}

	var warnings []AgentPriceInversionWarning

	// 1. Scan agentID's own retail template per-model rules.
	for tplID, ruleMap := range bundle.retailRules {
		tplName := ""
		if t := bundle.templates[tplID]; t != nil {
			tplName = t.Name
		}
		for modelName, rr := range ruleMap {
			wEff, err := resolveChainEffectiveWholesaleForModel(chain, modelName, agentID, overrideDefaultWholesale, overrideRuleMap)
			if err != nil {
				continue
			}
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

	// 2. Scan direct child agents (default wholesale ratio + per-model wholesale rules).
	children, err := model.ListDirectChildAgents(model.DB, agentID)
	if err != nil {
		return warnings, nil
	}
	parentDefaultWEff, _ := resolveChainEffectiveWholesaleForModel(chain, "", agentID, overrideDefaultWholesale, overrideRuleMap)
	for _, child := range children {
		if child == nil {
			continue
		}
		childBundle, err := loadAgentPricingBundle(child.ID)
		if err != nil {
			continue
		}
		childDefault, err := child.DefaultWholesaleRatio.Decimal()
		if err == nil && childDefault.GreaterThan(decimal.Zero) && childDefault.LessThan(parentDefaultWEff) {
			warnings = append(warnings, AgentPriceInversionWarning{
				ChildAgentID:   child.ID,
				ChildAgentName: child.Name,
				ModelName:      "*",
				WholesaleEff:   parentDefaultWEff.StringFixed(6),
				RetailEff:      childDefault.StringFixed(6),
			})
		}

		activeParentRules := overrideRuleMap
		if activeParentRules == nil {
			activeParentRules = bundle.wholesaleRules
		}
		checkedModels := make(map[string]struct{}, len(childBundle.wholesaleRules)+len(activeParentRules))
		for m := range childBundle.wholesaleRules {
			checkedModels[m] = struct{}{}
		}
		for m := range activeParentRules {
			checkedModels[m] = struct{}{}
		}
		for _, anc := range chain {
			if anc == nil || anc.ID == agentID {
				continue
			}
			if ancBundle, ancErr := loadAgentPricingBundle(anc.ID); ancErr == nil && ancBundle != nil {
				for m := range ancBundle.wholesaleRules {
					checkedModels[m] = struct{}{}
				}
			}
		}
		for modelName := range checkedModels {
			parentModelWEff, err := resolveChainEffectiveWholesaleForModel(chain, modelName, agentID, overrideDefaultWholesale, overrideRuleMap)
			if err != nil {
				continue
			}
			childModelWEff, _, _ := resolveWholesaleEffRatio(childBundle, modelName)
			if childModelWEff.LessThan(parentModelWEff) {
				warnings = append(warnings, AgentPriceInversionWarning{
					ChildAgentID:   child.ID,
					ChildAgentName: child.Name,
					ModelName:      modelName,
					WholesaleEff:   parentModelWEff.StringFixed(6),
					RetailEff:      childModelWEff.StringFixed(6),
				})
			}
		}
	}

	return warnings, nil
}

// ValidateAndNormalizePriceRules validates bounds, fixed_price eligibility, and
// monotonic anti-inversion rules before saving wholesale or retail price rules.
func ValidateAndNormalizePriceRules(scope string, agentID int64, templateID int64, rules []model.AgentPriceRule) ([]model.AgentPriceRule, []AgentPriceInversionWarning, error) {
	chain, err := model.GetAgentAncestorChain(model.DB, agentID)
	if err != nil {
		return nil, nil, err
	}
	targetAgent := chain[len(chain)-1]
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
		var effVal decimal.Decimal
		switch r.RuleType {
		case model.AgentPriceRuleTypeRatio:
			if val.GreaterThan(maxAgentRuleRatio) {
				return nil, nil, fmt.Errorf("%w: ratio exceeds 100 for %s", ErrAgentInvalidPriceRule, modelName)
			}
			effVal = val
		case model.AgentPriceRuleTypeFixedPrice:
			if val.GreaterThan(maxAgentRuleFixedPrice) {
				return nil, nil, fmt.Errorf("%w: fixed_price exceeds 1000 USD for %s", ErrAgentInvalidPriceRule, modelName)
			}
			basePrice, ok := GetPlatformFixedBasePrice(modelName)
			if !ok {
				return nil, nil, fmt.Errorf("%w: %s", ErrAgentFixedPriceUnsupported, modelName)
			}
			effVal = val.DivRound(basePrice, 12)
		default:
			return nil, nil, fmt.Errorf("%w: unsupported rule_type %s", ErrAgentInvalidPriceRule, r.RuleType)
		}

		// Downward wholesale config-time anti-inversion enforcement for L2/L3: W_child >= W_parent_eff.
		if scope == model.AgentPriceScopeWholesale && r.Enabled != 0 && targetAgent.EffectiveLevel() > 1 && len(chain) > 1 {
			parentWEff, err := resolveChainEffectiveWholesaleForModel(chain[:len(chain)-1], modelName, 0, nil, nil)
			if err != nil {
				return nil, nil, err
			}
			if effVal.LessThan(parentWEff) {
				return nil, nil, fmt.Errorf("%w: model %s child_wholesale_eff=%s < parent_wholesale_eff=%s",
					ErrAgentPriceInversion, modelName, effVal.StringFixed(6), parentWEff.StringFixed(6))
			}
		}

		// Retail config-time anti-inversion enforcement: R_eff >= W_eff (full ancestor floor).
		if scope == model.AgentPriceScopeRetail && r.Enabled != 0 {
			wEff, err := resolveChainEffectiveWholesaleForModel(chain, modelName, 0, nil, nil)
			if err != nil {
				return nil, nil, err
			}
			if effVal.LessThan(wEff) {
				return nil, nil, fmt.Errorf("%w: model %s retail_eff=%s < wholesale_eff=%s",
					ErrAgentPriceInversion, modelName, effVal.StringFixed(6), wEff.StringFixed(6))
			}
		}

		r.ModelName = modelName
		r.RuleValue = model.FormatDecimalString(val)
		if r.Enabled != 0 {
			r.Enabled = 1
		}
		normalized = append(normalized, r)
	}

	// For wholesale updates, scan own retail templates and direct children to surface inversion warnings.
	var warnings []AgentPriceInversionWarning
	if scope == model.AgentPriceScopeWholesale {
		warnings, _ = DetectDownstreamInversions(agentID, nil, normalized)
	}

	return normalized, warnings, nil
}

// ApplyAgentPricingDisplay filters and transforms /api/pricing output for agent
// sub-users and anonymous visitors on agent subdomains so only allowed models &
// retail prices are exposed (never wholesale prices or unauthorized models).
// Shares ResolveAgentPricingChain with relay so displayed price === charged price.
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
	var chain []*model.Agent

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
			chain = relayCtx.AncestorChain
		}
	}
	if agentID == 0 {
		domainCtx := GetAgentDomainContext(c)
		if domainCtx != nil && domainCtx.Kind == DomainKindAgent && domainCtx.Snapshot != nil {
			snap := domainCtx.Snapshot
			agentID = domainCtx.AgentID
			templateID = snap.DefaultTemplateID
			if snap.EffectiveAllowedModelsRestricted {
				allowedModels = snap.EffectiveAllowedModels
				modelRestricted = true
			} else {
				allowedModels = snap.AllowedModels
				modelRestricted = len(allowedModels) > 0
			}
			if snap.EffectiveAllowedGroupsRestricted {
				allowedGroups = snap.EffectiveAllowedGroups
				groupRestricted = true
			} else {
				allowedGroups = snap.AllowedGroups
				groupRestricted = len(allowedGroups) > 0
			}
		}
	}
	if agentID == 0 {
		return pricing, groupRatio, usableGroup
	}

	if len(chain) == 0 {
		var err error
		chain, err = model.GetAgentAncestorChain(model.DB, agentID)
		if err != nil || len(chain) == 0 {
			return pricing, groupRatio, usableGroup
		}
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

	unitGroup := decimal.NewFromInt(1)
	out := make([]model.Pricing, 0, len(pricing))
	for _, item := range pricing {
		if !IsModelAllowedByPolicy(allowedModels, modelRestricted, item.ModelName) {
			continue
		}
		if groupRestricted {
			keptGroups := make([]string, 0, len(item.EnableGroup))
			for _, g := range item.EnableGroup {
				if (g == "all" && (!groupRestricted || len(allowedGroups) > 0)) || IsGroupAllowedByPolicy(allowedGroups, groupRestricted, g) {
					keptGroups = append(keptGroups, g)
				}
			}
			if len(keptGroups) == 0 {
				continue
			}
			item.EnableGroup = keptGroups
		}

		chainSnap, err := ResolveAgentPricingChainSilent(chain, templateID, userID, item.ModelName, unitGroup, false)
		if err != nil || chainSnap == nil {
			continue
		}
		rEff := chainSnap.BilledEffRatio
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
			inCost, _, inErr := billingexpr.RunExpr(rawExpr, billingexpr.TokenParams{P: 1_000_000, C: 0, Len: 1000})
			outCost, _, outErr := billingexpr.RunExpr(rawExpr, billingexpr.TokenParams{P: 0, C: 1_000_000, Len: 1000})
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
