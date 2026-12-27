package service

import (
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// AgentReconcileReport captures the exact local conservation identity for any
// agent A in {L1, L2, L3} from strong-consistent main DB tables:
//
//	LHS-1 (PlatformNetFunded or ParentNetFunded + InitBalance) +
//	LHS-2 (AgentOnlineFunded) +
//	LHS-3 (SubUsersOnlineTopUp) +
//	LHS-4 (OverrideSettledProfit)
//	  ===
//	RHS-1 (AgentWalletQuota) +
//	RHS-2 (SubUsersWalletQuota) +
//	RHS-3 (NetTransferredToSubAgents) +
//	RHS-4 (AgentSelfNetConsumed) +
//	RHS-5 (SubUsersWholesaleConsumed, is_leaf_hop = 1) +
//	RHS-6 (PendingProfitQuota, is_leaf_hop = 1)
type AgentReconcileReport struct {
	AgentID                   int64 `json:"agent_id"`
	AgentUserID               int   `json:"agent_user_id"`
	Level                     int   `json:"level"`
	PlatformNetFunded         int64 `json:"platform_net_funded"`           // LHS-1 (L1 platform net funded + init balance)
	ParentNetFunded           int64 `json:"parent_net_funded"`             // LHS-1 (L2/L3 parent net funded)
	AgentOnlineFunded         int64 `json:"agent_online_funded"`           // LHS-2
	SubUsersOnlineTopUp       int64 `json:"sub_users_online_topup"`        // LHS-3
	OverrideSettledProfit     int64 `json:"override_settled_profit"`       // LHS-4 (is_leaf_hop = 0, settled)
	LHSTotal                  int64 `json:"lhs_total"`                     // LHS = LHS-1 + LHS-2 + LHS-3 + LHS-4
	AgentWalletQuota          int64 `json:"agent_wallet_quota"`            // RHS-1
	SubUsersWalletQuota       int64 `json:"sub_users_wallet_quota"`        // RHS-2
	NetTransferredToSubAgents int64 `json:"net_transferred_to_sub_agents"` // RHS-3 (transfer_to_sub_agent - recall_from_sub_agent)
	AgentSelfNetConsumed      int64 `json:"agent_self_net_consumed"`       // RHS-4
	SubUsersWholesaleConsumed int64 `json:"sub_users_wholesale_consumed"`  // RHS-5 (is_leaf_hop = 1, pending+settled)
	PendingProfitQuota        int64 `json:"pending_profit_quota"`          // RHS-6 (is_leaf_hop = 1, pending)
	RHSTotal                  int64 `json:"rhs_total"`
	Diff                      int64 `json:"diff"`
	Balanced                  bool  `json:"balanced"`

	// Informational breakdown metrics (outside LHS/RHS conservation terms)
	PendingOverrideProfit  int64 `json:"pending_override_profit"` // is_leaf_hop = 0, pending
	SettledProfitQuota     int64 `json:"settled_profit_quota"`    // total settled profit (direct + override)
	ReversedProfitQuota    int64 `json:"reversed_profit_quota"`
	SubUsersRetailConsumed int64 `json:"sub_users_retail_consumed"`
	DirectSubAgentCount    int64 `json:"direct_sub_agent_count"`
	BatchUpdateWarning     bool  `json:"batch_update_warning"`
	ComputedAt             int64 `json:"computed_at"`
}

// AgentTreeReconcileReport captures the whole-tree conservation identity for an
// L1 root agent tree T = {A | A.RootAgentID == rootAgentID}:
//
//	Tree LHS-1 (PlatformNetFunded + SUM(InitBalance)) +
//	Tree LHS-2 (SUM(AgentOnlineFunded)) +
//	Tree LHS-3 (SUM(SubUsersOnlineTopUp))
//	  ===
//	Tree RHS-1 (SUM(AgentsWallet)) +
//	Tree RHS-2 (SUM(SubUsersWallet)) +
//	Tree RHS-3 (L1 SelfNetConsumed) +
//	Tree RHS-4 (L1 All Downstream WholesaleConsumed) +
//	Tree RHS-5 (SUM(All Tree PendingProfit))
type AgentTreeReconcileReport struct {
	RootAgentID                     int64 `json:"root_agent_id"`
	RootAgentUserID                 int   `json:"root_agent_user_id"`
	AgentCount                      int   `json:"agent_count"`
	TreePlatformNetFunded           int64 `json:"tree_platform_net_funded"`           // Tree LHS-1
	TreeAgentOnlineFunded           int64 `json:"tree_agent_online_funded"`           // Tree LHS-2
	TreeSubUsersOnlineTopUp         int64 `json:"tree_sub_users_online_topup"`        // Tree LHS-3
	LHSTotal                        int64 `json:"lhs_total"`                          // Tree LHS
	TreeAgentsWalletQuota           int64 `json:"tree_agents_wallet_quota"`           // Tree RHS-1
	TreeSubUsersWalletQuota         int64 `json:"tree_sub_users_wallet_quota"`        // Tree RHS-2
	RootAgentSelfNetConsumed        int64 `json:"root_agent_self_net_consumed"`       // Tree RHS-3
	TreeDownstreamWholesaleConsumed int64 `json:"tree_downstream_wholesale_consumed"` // Tree RHS-4
	TreePendingProfitQuota          int64 `json:"tree_pending_profit_quota"`          // Tree RHS-5
	RHSTotal                        int64 `json:"rhs_total"`
	Diff                            int64 `json:"diff"`
	Balanced                        bool  `json:"balanced"`

	// Informational breakdown metrics
	TreeSettledProfitQuota  int64 `json:"tree_settled_profit_quota"`
	TreeReversedProfitQuota int64 `json:"tree_reversed_profit_quota"`
	BatchUpdateWarning      bool  `json:"batch_update_warning"`
	ComputedAt              int64 `json:"computed_at"`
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

	var ledgerSums []struct {
		Type   string
		Amount int64
	}
	if err := model.DB.Model(&model.AgentLedger{}).
		Where("agent_id = ?", agentID).
		Select("type, COALESCE(SUM(amount), 0) AS amount").
		Group("type").
		Scan(&ledgerSums).Error; err != nil {
		return nil, err
	}
	byType := make(map[string]int64, len(ledgerSums))
	for _, row := range ledgerSums {
		byType[row.Type] = row.Amount
	}

	platformNetFunded := byType[model.AgentLedgerTypeInitBalance] + byType[model.AgentLedgerTypePlatformFund] - byType[model.AgentLedgerTypePlatformDeduct]
	parentNetFunded := byType[model.AgentLedgerTypeParentFund] - byType[model.AgentLedgerTypeParentRecall]
	agentOnlineFunded := byType[model.AgentLedgerTypeAgentOnlineFund]
	subUsersOnlineTopUp := byType[model.AgentLedgerTypeSubOnlineTopUp]
	netTransferredToSubAgents := byType[model.AgentLedgerTypeTransferToSubAgent] - byType[model.AgentLedgerTypeRecallFromSubAgent]

	var overrideSettledProfit int64
	if err := model.DB.Model(&model.AgentProfitRecord{}).
		Where("agent_id = ? AND is_leaf_hop = 0 AND status = ?", agentID, model.AgentProfitStatusSettled).
		Select("COALESCE(SUM(profit_quota), 0)").
		Scan(&overrideSettledProfit).Error; err != nil {
		return nil, err
	}

	var pendingOverrideProfit int64
	if err := model.DB.Model(&model.AgentProfitRecord{}).
		Where("agent_id = ? AND is_leaf_hop = 0 AND status = ?", agentID, model.AgentProfitStatusPending).
		Select("COALESCE(SUM(profit_quota), 0)").
		Scan(&pendingOverrideProfit).Error; err != nil {
		return nil, err
	}

	lhsTotal := platformNetFunded + parentNetFunded + agentOnlineFunded + subUsersOnlineTopUp + overrideSettledProfit

	rhs1 := int64(agentUser.Quota)

	var rhs2 int64
	if err := model.DB.Table("users").
		Joins("JOIN agent_sub_users ON agent_sub_users.user_id = users.id").
		Where("agent_sub_users.agent_id = ?", agentID).
		Select("COALESCE(SUM(users.quota), 0)").
		Scan(&rhs2).Error; err != nil {
		return nil, err
	}

	rhs3 := netTransferredToSubAgents
	rhs4 := int64(agentUser.UsedQuota) - agent.InitialUsedQuota

	type profitAgg struct {
		RetailSum    int64
		WholesaleSum int64
		ProfitSum    int64
	}
	var leafActiveAgg profitAgg
	if err := model.DB.Model(&model.AgentProfitRecord{}).
		Where("agent_id = ? AND is_leaf_hop = 1 AND status IN ?", agentID, []string{model.AgentProfitStatusPending, model.AgentProfitStatusSettled}).
		Select("COALESCE(SUM(retail_quota), 0) AS retail_sum, COALESCE(SUM(wholesale_quota), 0) AS wholesale_sum, COALESCE(SUM(profit_quota), 0) AS profit_sum").
		Scan(&leafActiveAgg).Error; err != nil {
		return nil, err
	}
	rhs5 := leafActiveAgg.WholesaleSum

	var rhs6 int64
	if err := model.DB.Model(&model.AgentProfitRecord{}).
		Where("agent_id = ? AND is_leaf_hop = 1 AND status = ?", agentID, model.AgentProfitStatusPending).
		Select("COALESCE(SUM(profit_quota), 0)").
		Scan(&rhs6).Error; err != nil {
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

	var directSubAgentCount int64
	if err := model.DB.Model(&model.Agent{}).Where("parent_agent_id = ?", agentID).Count(&directSubAgentCount).Error; err != nil {
		return nil, err
	}

	rhsTotal := rhs1 + rhs2 + rhs3 + rhs4 + rhs5 + rhs6
	diff := lhsTotal - rhsTotal

	return &AgentReconcileReport{
		AgentID:                   agent.ID,
		AgentUserID:               agent.UserID,
		Level:                     agent.EffectiveLevel(),
		PlatformNetFunded:         platformNetFunded,
		ParentNetFunded:           parentNetFunded,
		AgentOnlineFunded:         agentOnlineFunded,
		SubUsersOnlineTopUp:       subUsersOnlineTopUp,
		OverrideSettledProfit:     overrideSettledProfit,
		LHSTotal:                  lhsTotal,
		AgentWalletQuota:          rhs1,
		SubUsersWalletQuota:       rhs2,
		NetTransferredToSubAgents: rhs3,
		AgentSelfNetConsumed:      rhs4,
		SubUsersWholesaleConsumed: rhs5,
		PendingProfitQuota:        rhs6,
		RHSTotal:                  rhsTotal,
		Diff:                      diff,
		Balanced:                  diff == 0,
		PendingOverrideProfit:     pendingOverrideProfit,
		SettledProfitQuota:        settledProfit,
		ReversedProfitQuota:       reversedProfit,
		SubUsersRetailConsumed:    leafActiveAgg.RetailSum,
		DirectSubAgentCount:       directSubAgentCount,
		BatchUpdateWarning:        common.BatchUpdateEnabled,
		ComputedAt:                common.GetTimestamp(),
	}, nil
}

// ReconcileAgentsBatch computes local AgentReconcileReport for every agent in
// agents using 5 constant batched GROUP BY queries (eliminating N+1 in tree reconciliation).
func ReconcileAgentsBatch(agents []*model.Agent) (map[int64]*AgentReconcileReport, error) {
	reports := make(map[int64]*AgentReconcileReport, len(agents))
	if len(agents) == 0 {
		return reports, nil
	}
	agentIDs := make([]int64, 0, len(agents))
	userIDs := make([]int, 0, len(agents))
	for _, a := range agents {
		if a == nil {
			continue
		}
		agentIDs = append(agentIDs, a.ID)
		userIDs = append(userIDs, a.UserID)
	}
	if len(agentIDs) == 0 {
		return reports, nil
	}

	var users []model.User
	if err := model.DB.Unscoped().Select("id, quota, used_quota").Where("id IN ?", userIDs).Find(&users).Error; err != nil {
		return nil, err
	}
	userByID := make(map[int]model.User, len(users))
	for _, u := range users {
		userByID[u.Id] = u
	}

	var ledgerRows []struct {
		AgentID int64
		Type    string
		Amount  int64
	}
	if err := model.DB.Model(&model.AgentLedger{}).
		Where("agent_id IN ?", agentIDs).
		Select("agent_id, type, COALESCE(SUM(amount), 0) AS amount").
		Group("agent_id, type").
		Scan(&ledgerRows).Error; err != nil {
		return nil, err
	}
	ledgerByAgent := make(map[int64]map[string]int64, len(agentIDs))
	for _, r := range ledgerRows {
		if ledgerByAgent[r.AgentID] == nil {
			ledgerByAgent[r.AgentID] = make(map[string]int64)
		}
		ledgerByAgent[r.AgentID][r.Type] = r.Amount
	}

	var subWalletRows []struct {
		AgentID int64
		Total   int64
	}
	if err := model.DB.Table("users").
		Joins("JOIN agent_sub_users ON agent_sub_users.user_id = users.id").
		Where("agent_sub_users.agent_id IN ?", agentIDs).
		Select("agent_sub_users.agent_id AS agent_id, COALESCE(SUM(users.quota), 0) AS total").
		Group("agent_sub_users.agent_id").
		Scan(&subWalletRows).Error; err != nil {
		return nil, err
	}
	subWalletByAgent := make(map[int64]int64, len(subWalletRows))
	for _, r := range subWalletRows {
		subWalletByAgent[r.AgentID] = r.Total
	}

	var profitRows []struct {
		AgentID      int64
		IsLeafHop    int
		Status       string
		RetailSum    int64
		WholesaleSum int64
		ProfitSum    int64
	}
	if err := model.DB.Model(&model.AgentProfitRecord{}).
		Where("agent_id IN ?", agentIDs).
		Select("agent_id, is_leaf_hop, status, COALESCE(SUM(retail_quota), 0) AS retail_sum, COALESCE(SUM(wholesale_quota), 0) AS wholesale_sum, COALESCE(SUM(profit_quota), 0) AS profit_sum").
		Group("agent_id, is_leaf_hop, status").
		Scan(&profitRows).Error; err != nil {
		return nil, err
	}
	type agentProfitMetrics struct {
		overrideSettled int64
		pendingOverride int64
		leafRetail      int64
		leafWholesale   int64
		leafPending     int64
		settledTotal    int64
		reversedTotal   int64
	}
	profitByAgent := make(map[int64]*agentProfitMetrics, len(agentIDs))
	for _, r := range profitRows {
		m := profitByAgent[r.AgentID]
		if m == nil {
			m = &agentProfitMetrics{}
			profitByAgent[r.AgentID] = m
		}
		switch r.Status {
		case model.AgentProfitStatusSettled:
			m.settledTotal += r.ProfitSum
			if r.IsLeafHop == 0 {
				m.overrideSettled += r.ProfitSum
			} else {
				m.leafRetail += r.RetailSum
				m.leafWholesale += r.WholesaleSum
			}
		case model.AgentProfitStatusPending:
			if r.IsLeafHop == 0 {
				m.pendingOverride += r.ProfitSum
			} else {
				m.leafRetail += r.RetailSum
				m.leafWholesale += r.WholesaleSum
				m.leafPending += r.ProfitSum
			}
		case model.AgentProfitStatusReversed:
			m.reversedTotal += r.ProfitSum
		}
	}

	var childCountRows []struct {
		ParentAgentID int64
		Cnt           int64
	}
	if err := model.DB.Model(&model.Agent{}).
		Where("parent_agent_id IN ?", agentIDs).
		Select("parent_agent_id, COUNT(*) AS cnt").
		Group("parent_agent_id").
		Scan(&childCountRows).Error; err != nil {
		return nil, err
	}
	childCountByAgent := make(map[int64]int64, len(childCountRows))
	for _, r := range childCountRows {
		childCountByAgent[r.ParentAgentID] = r.Cnt
	}

	now := common.GetTimestamp()
	for _, a := range agents {
		if a == nil {
			continue
		}
		u := userByID[a.UserID]
		byType := ledgerByAgent[a.ID]
		pm := profitByAgent[a.ID]
		if pm == nil {
			pm = &agentProfitMetrics{}
		}

		platformNetFunded := byType[model.AgentLedgerTypeInitBalance] + byType[model.AgentLedgerTypePlatformFund] - byType[model.AgentLedgerTypePlatformDeduct]
		parentNetFunded := byType[model.AgentLedgerTypeParentFund] - byType[model.AgentLedgerTypeParentRecall]
		agentOnlineFunded := byType[model.AgentLedgerTypeAgentOnlineFund]
		subUsersOnlineTopUp := byType[model.AgentLedgerTypeSubOnlineTopUp]
		netTransferredToSubAgents := byType[model.AgentLedgerTypeTransferToSubAgent] - byType[model.AgentLedgerTypeRecallFromSubAgent]

		lhsTotal := platformNetFunded + parentNetFunded + agentOnlineFunded + subUsersOnlineTopUp + pm.overrideSettled
		rhs1 := int64(u.Quota)
		rhs2 := subWalletByAgent[a.ID]
		rhs3 := netTransferredToSubAgents
		rhs4 := int64(u.UsedQuota) - a.InitialUsedQuota
		rhs5 := pm.leafWholesale
		rhs6 := pm.leafPending
		rhsTotal := rhs1 + rhs2 + rhs3 + rhs4 + rhs5 + rhs6
		diff := lhsTotal - rhsTotal

		reports[a.ID] = &AgentReconcileReport{
			AgentID:                   a.ID,
			AgentUserID:               a.UserID,
			Level:                     a.EffectiveLevel(),
			PlatformNetFunded:         platformNetFunded,
			ParentNetFunded:           parentNetFunded,
			AgentOnlineFunded:         agentOnlineFunded,
			SubUsersOnlineTopUp:       subUsersOnlineTopUp,
			OverrideSettledProfit:     pm.overrideSettled,
			LHSTotal:                  lhsTotal,
			AgentWalletQuota:          rhs1,
			SubUsersWalletQuota:       rhs2,
			NetTransferredToSubAgents: rhs3,
			AgentSelfNetConsumed:      rhs4,
			SubUsersWholesaleConsumed: rhs5,
			PendingProfitQuota:        rhs6,
			RHSTotal:                  rhsTotal,
			Diff:                      diff,
			Balanced:                  diff == 0,
			PendingOverrideProfit:     pm.pendingOverride,
			SettledProfitQuota:        pm.settledTotal,
			ReversedProfitQuota:       pm.reversedTotal,
			SubUsersRetailConsumed:    pm.leafRetail,
			DirectSubAgentCount:       childCountByAgent[a.ID],
			BatchUpdateWarning:        common.BatchUpdateEnabled,
			ComputedAt:                now,
		}
	}
	return reports, nil
}

// ReconcileAgentTree computes the whole-tree conservation equation across all
// agents in rootAgentID's L1 tree (WHERE root_agent_id = rootAgentID).
func ReconcileAgentTree(rootAgentID int64) (*AgentTreeReconcileReport, error) {
	rootAgent, err := model.GetAgentByID(rootAgentID)
	if err != nil {
		return nil, err
	}
	if rootAgent.EffectiveLevel() != 1 || rootAgent.ParentAgentID != 0 {
		return nil, &model.AgentValidationError{Message: "Tree reconciliation requires a level-1 root agent"}
	}

	treeAgents, err := model.ListAgentTree(model.DB, rootAgent.ID)
	if err != nil {
		return nil, err
	}
	if len(treeAgents) == 0 {
		treeAgents = []*model.Agent{rootAgent}
	}

	treeAgentIDs := make([]int64, 0, len(treeAgents))
	treeUserIDs := make([]int, 0, len(treeAgents))
	for _, a := range treeAgents {
		if a == nil {
			continue
		}
		treeAgentIDs = append(treeAgentIDs, a.ID)
		treeUserIDs = append(treeUserIDs, a.UserID)
	}

	var rootUser model.User
	if err := model.DB.Unscoped().Where("id = ?", rootAgent.UserID).First(&rootUser).Error; err != nil {
		return nil, err
	}

	var ledgerSums []struct {
		Type   string
		Amount int64
	}
	if err := model.DB.Model(&model.AgentLedger{}).
		Where("agent_id IN ?", treeAgentIDs).
		Select("type, COALESCE(SUM(amount), 0) AS amount").
		Group("type").
		Scan(&ledgerSums).Error; err != nil {
		return nil, err
	}
	byType := make(map[string]int64, len(ledgerSums))
	for _, row := range ledgerSums {
		byType[row.Type] = row.Amount
	}

	treeLHS1 := byType[model.AgentLedgerTypeInitBalance] + byType[model.AgentLedgerTypePlatformFund] - byType[model.AgentLedgerTypePlatformDeduct]
	treeLHS2 := byType[model.AgentLedgerTypeAgentOnlineFund]
	treeLHS3 := byType[model.AgentLedgerTypeSubOnlineTopUp]
	lhsTotal := treeLHS1 + treeLHS2 + treeLHS3

	var treeRHS1 int64
	if err := model.DB.Unscoped().Model(&model.User{}).
		Where("id IN ?", treeUserIDs).
		Select("COALESCE(SUM(quota), 0)").
		Scan(&treeRHS1).Error; err != nil {
		return nil, err
	}

	var treeRHS2 int64
	if err := model.DB.Table("users").
		Joins("JOIN agent_sub_users ON agent_sub_users.user_id = users.id").
		Where("agent_sub_users.agent_id IN ?", treeAgentIDs).
		Select("COALESCE(SUM(users.quota), 0)").
		Scan(&treeRHS2).Error; err != nil {
		return nil, err
	}

	treeRHS3 := int64(rootUser.UsedQuota) - rootAgent.InitialUsedQuota

	// Every downstream consumption inside the tree (L1 sub-user, L2 self, L2 sub-user,
	// L3 self, L3 sub-user) has exactly one hop record on rootAgent.ID whose
	// wholesale_quota equals platform wholesale cost Q_1.
	var treeRHS4 int64
	if err := model.DB.Model(&model.AgentProfitRecord{}).
		Where("agent_id = ? AND status IN ?", rootAgent.ID, []string{model.AgentProfitStatusPending, model.AgentProfitStatusSettled}).
		Select("COALESCE(SUM(wholesale_quota), 0)").
		Scan(&treeRHS4).Error; err != nil {
		return nil, err
	}

	var profitByStatus []struct {
		Status    string
		ProfitSum int64
	}
	if err := model.DB.Model(&model.AgentProfitRecord{}).
		Where("agent_id IN ?", treeAgentIDs).
		Select("status, COALESCE(SUM(profit_quota), 0) AS profit_sum").
		Group("status").
		Scan(&profitByStatus).Error; err != nil {
		return nil, err
	}
	var treeRHS5, treeSettled, treeReversed int64
	for _, row := range profitByStatus {
		switch row.Status {
		case model.AgentProfitStatusPending:
			treeRHS5 = row.ProfitSum
		case model.AgentProfitStatusSettled:
			treeSettled = row.ProfitSum
		case model.AgentProfitStatusReversed:
			treeReversed = row.ProfitSum
		}
	}

	rhsTotal := treeRHS1 + treeRHS2 + treeRHS3 + treeRHS4 + treeRHS5
	diff := lhsTotal - rhsTotal

	return &AgentTreeReconcileReport{
		RootAgentID:                     rootAgent.ID,
		RootAgentUserID:                 rootAgent.UserID,
		AgentCount:                      len(treeAgents),
		TreePlatformNetFunded:           treeLHS1,
		TreeAgentOnlineFunded:           treeLHS2,
		TreeSubUsersOnlineTopUp:         treeLHS3,
		LHSTotal:                        lhsTotal,
		TreeAgentsWalletQuota:           treeRHS1,
		TreeSubUsersWalletQuota:         treeRHS2,
		RootAgentSelfNetConsumed:        treeRHS3,
		TreeDownstreamWholesaleConsumed: treeRHS4,
		TreePendingProfitQuota:          treeRHS5,
		RHSTotal:                        rhsTotal,
		Diff:                            diff,
		Balanced:                        diff == 0,
		TreeSettledProfitQuota:          treeSettled,
		TreeReversedProfitQuota:         treeReversed,
		BatchUpdateWarning:              common.BatchUpdateEnabled,
		ComputedAt:                      common.GetTimestamp(),
	}, nil
}

type AgentOverviewStats struct {
	AgentWalletQuota          int64                 `json:"agent_wallet_quota"`
	SubUsersWalletQuota       int64                 `json:"sub_users_wallet_quota"`
	ActiveSubUsers            int64                 `json:"active_sub_users"`
	TotalSubUsers             int64                 `json:"total_sub_users"`
	DirectSubAgentCount       int64                 `json:"direct_sub_agent_count"`
	ParentNetFunded           int64                 `json:"parent_net_funded"`
	OverrideSettledProfit     int64                 `json:"override_settled_profit"`
	PendingOverrideProfit     int64                 `json:"pending_override_profit"`
	NetTransferredToSubAgents int64                 `json:"net_transferred_to_sub_agents"`
	TodayRetailQuota          int64                 `json:"today_retail_quota"`
	TodayProfitQuota          int64                 `json:"today_profit_quota"`
	MonthRetailQuota          int64                 `json:"month_retail_quota"`
	MonthProfitQuota          int64                 `json:"month_profit_quota"`
	PendingProfitQuota        int64                 `json:"pending_profit_quota"`
	SettledProfitQuota        int64                 `json:"settled_profit_quota"`
	Reconcile                 *AgentReconcileReport `json:"reconcile"`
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
		AgentWalletQuota:          reconcile.AgentWalletQuota,
		SubUsersWalletQuota:       reconcile.SubUsersWalletQuota,
		ActiveSubUsers:            activeSubs,
		TotalSubUsers:             totalSubs,
		DirectSubAgentCount:       reconcile.DirectSubAgentCount,
		ParentNetFunded:           reconcile.ParentNetFunded,
		OverrideSettledProfit:     reconcile.OverrideSettledProfit,
		PendingOverrideProfit:     reconcile.PendingOverrideProfit,
		NetTransferredToSubAgents: reconcile.NetTransferredToSubAgents,
		TodayRetailQuota:          todayAgg.RetailSum,
		TodayProfitQuota:          todayAgg.ProfitSum,
		MonthRetailQuota:          monthAgg.RetailSum,
		MonthProfitQuota:          monthAgg.ProfitSum,
		PendingProfitQuota:        reconcile.PendingProfitQuota + reconcile.PendingOverrideProfit,
		SettledProfitQuota:        reconcile.SettledProfitQuota,
		Reconcile:                 reconcile,
	}, nil
}
