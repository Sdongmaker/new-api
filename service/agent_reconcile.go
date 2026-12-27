package service

import (
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// AgentReconcileReport captures the exact identity equation from strong-consistent
// main DB tables:
//
//	LHS (PlatformNetFunded + AgentOnlineFunded + SubUsersOnlineTopUp) ==
//	    RHS1 (AgentWallet) + RHS2 (SubUsersWallet) +
//	    RHS3 (AgentSelfConsumed) + RHS4 (SubUsersWholesaleConsumed) +
//	    RHS5 (PendingProfit)
type AgentReconcileReport struct {
	AgentID                   int64 `json:"agent_id"`
	AgentUserID               int   `json:"agent_user_id"`
	PlatformNetFunded         int64 `json:"platform_net_funded"`          // LHS-1
	AgentOnlineFunded         int64 `json:"agent_online_funded"`          // LHS-2
	SubUsersOnlineTopUp       int64 `json:"sub_users_online_topup"`       // LHS-3
	LHSTotal                  int64 `json:"lhs_total"`                    // LHS = LHS-1 + LHS-2 + LHS-3
	AgentWalletQuota          int64 `json:"agent_wallet_quota"`           // RHS-1
	SubUsersWalletQuota       int64 `json:"sub_users_wallet_quota"`       // RHS-2
	AgentSelfNetConsumed      int64 `json:"agent_self_net_consumed"`      // RHS-3
	SubUsersWholesaleConsumed int64 `json:"sub_users_wholesale_consumed"` // RHS-4
	PendingProfitQuota        int64 `json:"pending_profit_quota"`         // RHS-5
	RHSTotal                  int64 `json:"rhs_total"`
	Diff                      int64 `json:"diff"`
	Balanced                  bool  `json:"balanced"`

	// Informational breakdown metrics
	SettledProfitQuota     int64 `json:"settled_profit_quota"`
	ReversedProfitQuota    int64 `json:"reversed_profit_quota"`
	SubUsersRetailConsumed int64 `json:"sub_users_retail_consumed"`
	BatchUpdateWarning     bool  `json:"batch_update_warning"`
	ComputedAt             int64 `json:"computed_at"`
}

func ReconcileAgent(agentID int64) (*AgentReconcileReport, error) {
	agent, err := model.GetAgentByID(agentID)
	if err != nil {
		return nil, err
	}

	var agentUser model.User
	// P1-8: use Unscoped() so reconciliation never breaks if a user row was soft-deleted.
	if err := model.DB.Unscoped().Where("id = ?", agent.UserID).First(&agentUser).Error; err != nil {
		return nil, err
	}

	var fundedSum int64
	if err := model.DB.Model(&model.AgentLedger{}).
		Where("agent_id = ? AND type IN ?", agentID, []string{model.AgentLedgerTypeInitBalance, model.AgentLedgerTypePlatformFund}).
		Select("COALESCE(SUM(amount), 0)").
		Scan(&fundedSum).Error; err != nil {
		return nil, err
	}

	var deductedSum int64
	if err := model.DB.Model(&model.AgentLedger{}).
		Where("agent_id = ? AND type = ?", agentID, model.AgentLedgerTypePlatformDeduct).
		Select("COALESCE(SUM(amount), 0)").
		Scan(&deductedSum).Error; err != nil {
		return nil, err
	}
	platformNetFunded := fundedSum - deductedSum

	var agentOnlineFunded int64
	if err := model.DB.Model(&model.AgentLedger{}).
		Where("agent_id = ? AND type = ?", agentID, model.AgentLedgerTypeAgentOnlineFund).
		Select("COALESCE(SUM(amount), 0)").
		Scan(&agentOnlineFunded).Error; err != nil {
		return nil, err
	}

	var subUsersOnlineTopUp int64
	if err := model.DB.Model(&model.AgentLedger{}).
		Where("agent_id = ? AND type = ?", agentID, model.AgentLedgerTypeSubOnlineTopUp).
		Select("COALESCE(SUM(amount), 0)").
		Scan(&subUsersOnlineTopUp).Error; err != nil {
		return nil, err
	}

	lhsTotal := platformNetFunded + agentOnlineFunded + subUsersOnlineTopUp

	rhs1 := int64(agentUser.Quota)

	var rhs2 int64
	if err := model.DB.Table("users").
		Joins("JOIN agent_sub_users ON agent_sub_users.user_id = users.id").
		Where("agent_sub_users.agent_id = ?", agentID).
		Select("COALESCE(SUM(users.quota), 0)").
		Scan(&rhs2).Error; err != nil {
		return nil, err
	}

	rhs3 := int64(agentUser.UsedQuota) - agent.InitialUsedQuota

	type profitAgg struct {
		RetailSum    int64
		WholesaleSum int64
		ProfitSum    int64
	}
	var activeAgg profitAgg
	if err := model.DB.Model(&model.AgentProfitRecord{}).
		Where("agent_id = ? AND status IN ?", agentID, []string{model.AgentProfitStatusPending, model.AgentProfitStatusSettled}).
		Select("COALESCE(SUM(retail_quota), 0) AS retail_sum, COALESCE(SUM(wholesale_quota), 0) AS wholesale_sum, COALESCE(SUM(profit_quota), 0) AS profit_sum").
		Scan(&activeAgg).Error; err != nil {
		return nil, err
	}
	rhs4 := activeAgg.WholesaleSum

	var rhs5 int64
	if err := model.DB.Model(&model.AgentProfitRecord{}).
		Where("agent_id = ? AND status = ?", agentID, model.AgentProfitStatusPending).
		Select("COALESCE(SUM(profit_quota), 0)").
		Scan(&rhs5).Error; err != nil {
		return nil, err
	}

	var settledProfit int64
	if err := model.DB.Model(&model.AgentProfitRecord{}).
		Where("agent_id = ? AND status = ?", agentID, model.AgentProfitStatusSettled).
		Select("COALESCE(SUM(profit_quota), 0)").
		Scan(&settledProfit).Error; err != nil {
		return nil, err
	}

	var reversedProfit int64
	if err := model.DB.Model(&model.AgentProfitRecord{}).
		Where("agent_id = ? AND status = ?", agentID, model.AgentProfitStatusReversed).
		Select("COALESCE(SUM(profit_quota), 0)").
		Scan(&reversedProfit).Error; err != nil {
		return nil, err
	}

	rhsTotal := rhs1 + rhs2 + rhs3 + rhs4 + rhs5
	diff := lhsTotal - rhsTotal

	return &AgentReconcileReport{
		AgentID:                   agent.ID,
		AgentUserID:               agent.UserID,
		PlatformNetFunded:         platformNetFunded,
		AgentOnlineFunded:         agentOnlineFunded,
		SubUsersOnlineTopUp:       subUsersOnlineTopUp,
		LHSTotal:                  lhsTotal,
		AgentWalletQuota:          rhs1,
		SubUsersWalletQuota:       rhs2,
		AgentSelfNetConsumed:      rhs3,
		SubUsersWholesaleConsumed: rhs4,
		PendingProfitQuota:        rhs5,
		RHSTotal:                  rhsTotal,
		Diff:                      diff,
		Balanced:                  diff == 0,
		SettledProfitQuota:        settledProfit,
		ReversedProfitQuota:       reversedProfit,
		SubUsersRetailConsumed:    activeAgg.RetailSum,
		BatchUpdateWarning:        common.BatchUpdateEnabled,
		ComputedAt:                common.GetTimestamp(),
	}, nil
}

type AgentOverviewStats struct {
	AgentWalletQuota    int64                 `json:"agent_wallet_quota"`
	SubUsersWalletQuota int64                 `json:"sub_users_wallet_quota"`
	ActiveSubUsers      int64                 `json:"active_sub_users"`
	TotalSubUsers       int64                 `json:"total_sub_users"`
	TodayRetailQuota    int64                 `json:"today_retail_quota"`
	TodayProfitQuota    int64                 `json:"today_profit_quota"`
	MonthRetailQuota    int64                 `json:"month_retail_quota"`
	MonthProfitQuota    int64                 `json:"month_profit_quota"`
	PendingProfitQuota  int64                 `json:"pending_profit_quota"`
	SettledProfitQuota  int64                 `json:"settled_profit_quota"`
	Reconcile           *AgentReconcileReport `json:"reconcile"`
}

func GetAgentOverview(agentID int64) (*AgentOverviewStats, error) {
	reconcile, err := ReconcileAgent(agentID)
	if err != nil {
		return nil, err
	}

	var totalSubs, activeSubs int64
	_ = model.DB.Model(&model.AgentSubUser{}).Where("agent_id = ?", agentID).Count(&totalSubs).Error
	_ = model.DB.Model(&model.AgentSubUser{}).Where("agent_id = ? AND status = ?", agentID, model.AgentSubUserStatusActive).Count(&activeSubs).Error

	nowLocal := time.Now().In(agentDailyLocation)
	dayStart := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, agentDailyLocation).Unix()
	monthStart := time.Date(nowLocal.Year(), nowLocal.Month(), 1, 0, 0, 0, 0, agentDailyLocation).Unix()

	type periodAgg struct {
		RetailSum int64
		ProfitSum int64
	}
	var todayAgg, monthAgg periodAgg
	statuses := []string{model.AgentProfitStatusPending, model.AgentProfitStatusSettled}
	_ = model.DB.Model(&model.AgentProfitRecord{}).
		Where("agent_id = ? AND status IN ? AND created_at >= ?", agentID, statuses, dayStart).
		Select("COALESCE(SUM(retail_quota), 0) AS retail_sum, COALESCE(SUM(profit_quota), 0) AS profit_sum").
		Scan(&todayAgg).Error
	_ = model.DB.Model(&model.AgentProfitRecord{}).
		Where("agent_id = ? AND status IN ? AND created_at >= ?", agentID, statuses, monthStart).
		Select("COALESCE(SUM(retail_quota), 0) AS retail_sum, COALESCE(SUM(profit_quota), 0) AS profit_sum").
		Scan(&monthAgg).Error

	return &AgentOverviewStats{
		AgentWalletQuota:    reconcile.AgentWalletQuota,
		SubUsersWalletQuota: reconcile.SubUsersWalletQuota,
		ActiveSubUsers:      activeSubs,
		TotalSubUsers:       totalSubs,
		TodayRetailQuota:    todayAgg.RetailSum,
		TodayProfitQuota:    todayAgg.ProfitSum,
		MonthRetailQuota:    monthAgg.RetailSum,
		MonthProfitQuota:    monthAgg.ProfitSum,
		PendingProfitQuota:  reconcile.PendingProfitQuota,
		SettledProfitQuota:  reconcile.SettledProfitQuota,
		Reconcile:           reconcile,
	}, nil
}
