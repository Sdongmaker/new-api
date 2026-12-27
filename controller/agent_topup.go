package controller

import (
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/gin-gonic/gin"
)

// shouldForceAgentBaseTopUpPricing reports whether userID is an agent or agent
// sub-user that MUST pay at platform base rate with TopupGroupRatio=1.0 and
// AmountDiscount=1.0 to prevent group/tier discount arbitrage.
func shouldForceAgentBaseTopUpPricing(userID int) (bool, error) {
	if !agent_setting.IsEnabled() || userID <= 0 {
		return false, nil
	}
	isAgent, isSubUser, err := model.IsUserAgentOrSubUser(userID)
	if err != nil {
		return false, err
	}
	return isAgent || isSubUser, nil
}

// applyAgentTopUpInfoOverrides ensures /api/user/topup/info returns exact
// parity with backend payment calculation for agents and sub-users (no tiered
// amount discount, no Creem fixed-price bundles, and no redemption channel).
// Fails closed if agent/sub-user lookup errors.
func applyAgentTopUpInfoOverrides(userID int, data gin.H) {
	if data == nil {
		return
	}
	forceBaseRate, err := shouldForceAgentBaseTopUpPricing(userID)
	if err == nil && !forceBaseRate {
		return
	}
	data["discount"] = map[int]float64{}
	data["enable_redemption"] = false
	data["enable_creem_topup"] = false
	data["creem_products"] = "[]"
	data["topup_link"] = ""
}
