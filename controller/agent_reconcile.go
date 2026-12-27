package controller

import (
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func AdminGetAgentReconcile(c *gin.Context) {
	agentID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || agentID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	report, err := service.ReconcileAgent(agentID)
	if err != nil {
		writeAgentModelError(c, err)
		return
	}
	ledgers, _, _ := model.ListAgentLedgers(agentID, model.AgentLedgerFilter{}, 0, 20)
	common.ApiSuccess(c, gin.H{
		"reconcile":      report,
		"recent_ledgers": ledgers,
	})
}

type adminTreeReconcileNode struct {
	AgentID         int64                         `json:"agent_id"`
	Code            string                        `json:"code"`
	Name            string                        `json:"name"`
	Level           int                           `json:"level"`
	ParentAgentID   int64                         `json:"parent_agent_id"`
	SubdomainPrefix string                        `json:"subdomain_prefix"`
	Status          int                           `json:"status"`
	EffectiveStatus int                           `json:"effective_status"`
	Reconcile       *service.AgentReconcileReport `json:"reconcile"`
}

type adminTreeReconcileResponse struct {
	*service.AgentTreeReconcileReport
	Nodes []adminTreeReconcileNode `json:"nodes"`
}

func AdminGetAgentReconcileTree(c *gin.Context) {
	agentID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || agentID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	treeReport, err := service.ReconcileAgentTree(agentID)
	if err != nil {
		writeAgentModelError(c, err)
		return
	}
	treeAgents, err := model.ListAgentTree(model.DB, agentID)
	if err != nil {
		writeAgentModelError(c, err)
		return
	}
	stats := model.BatchGetAgentStats(treeAgents)
	localReports, batchErr := service.ReconcileAgentsBatch(treeAgents)
	if batchErr != nil {
		writeAgentModelError(c, batchErr)
		return
	}
	nodes := make([]adminTreeReconcileNode, 0, len(treeAgents))
	for _, ag := range treeAgents {
		if ag == nil {
			continue
		}
		effStatus := stats[ag.ID].EffectiveStatus
		if effStatus == 0 {
			effStatus = ag.Status
		}
		nodes = append(nodes, adminTreeReconcileNode{
			AgentID:         ag.ID,
			Code:            ag.Code,
			Name:            ag.Name,
			Level:           ag.EffectiveLevel(),
			ParentAgentID:   ag.ParentAgentID,
			SubdomainPrefix: ag.SubdomainPrefix,
			Status:          ag.Status,
			EffectiveStatus: effStatus,
			Reconcile:       localReports[ag.ID],
		})
	}
	common.ApiSuccess(c, adminTreeReconcileResponse{
		AgentTreeReconcileReport: treeReport,
		Nodes:                    nodes,
	})
}

func AdminSettleAgentProfitNow(c *gin.Context) {
	agentID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || agentID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	res, err := service.SettleDueAgentProfits(agentID, 500)
	if err != nil {
		writeAgentModelError(c, err)
		return
	}
	model.RecordAgentAuditLog(c, model.RecordAgentAuditParams{
		AgentID:       agentID,
		ActorUserID:   c.GetInt("id"),
		ActorUsername: c.GetString("username"),
		ActorRole:     roleNameForAudit(c.GetInt("role")),
		Action:        "profit.settle_now",
		TargetType:    "agent",
		TargetID:      strconv.FormatInt(agentID, 10),
		After:         res,
	})
	common.ApiSuccess(c, res)
}

func AgentGetOverview(c *gin.Context) {
	agent, ok := middleware.GetAgentFromContext(c)
	if !ok {
		common.ApiErrorT(c, "Unauthorized")
		return
	}
	stats, err := service.GetAgentOverview(agent.ID)
	if err != nil {
		writeAgentModelError(c, err)
		return
	}
	common.ApiSuccess(c, stats)
}

func AgentGetReconcile(c *gin.Context) {
	agent, ok := middleware.GetAgentFromContext(c)
	if !ok {
		common.ApiErrorT(c, "Unauthorized")
		return
	}
	report, err := service.ReconcileAgent(agent.ID)
	if err != nil {
		writeAgentModelError(c, err)
		return
	}
	common.ApiSuccess(c, report)
}

type agentProfitListItem struct {
	*model.AgentProfitRecord
	ChildAgentName string `json:"child_agent_name,omitempty"`
	ChildAgentCode string `json:"child_agent_code,omitempty"`
}

func scrubOverridePricingSnapshot(raw model.JSONText, childAgentID int64) model.JSONText {
	if strings.TrimSpace(string(raw)) == "" {
		return raw
	}
	var payload map[string]any
	if err := common.UnmarshalJsonStr(string(raw), &payload); err != nil {
		return ""
	}
	payload["sub_user_id"] = 0
	payload["source_agent_id"] = childAgentID
	b, err := common.Marshal(payload)
	if err != nil {
		return ""
	}
	return model.JSONText(string(b))
}

func AgentListProfits(c *gin.Context) {
	agent, ok := middleware.GetAgentFromContext(c)
	if !ok {
		common.ApiErrorT(c, "Unauthorized")
		return
	}
	pageInfo := common.GetPageQuery(c)
	subUserID, _ := strconv.Atoi(c.Query("sub_user_id"))
	startTs, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTs, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	rows, total, err := model.ListAgentProfitRecords(agent.ID, model.AgentProfitFilter{
		Status:         strings.TrimSpace(c.Query("status")),
		SubUserID:      subUserID,
		ModelName:      strings.TrimSpace(c.Query("model_name")),
		StartTimestamp: startTs,
		EndTimestamp:   endTs,
	}, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	childIDSet := make(map[int64]struct{}, len(rows))
	for _, r := range rows {
		if r != nil && r.ChildAgentID > 0 {
			childIDSet[r.ChildAgentID] = struct{}{}
		}
	}
	childInfoMap := make(map[int64]struct {
		Name string
		Code string
	}, len(childIDSet))
	if len(childIDSet) > 0 && model.DB != nil {
		childIDs := make([]int64, 0, len(childIDSet))
		for id := range childIDSet {
			childIDs = append(childIDs, id)
		}
		var childRows []struct {
			ID   int64
			Name string
			Code string
		}
		if err := model.DB.Model(&model.Agent{}).Select("id, name, code").Where("id IN ?", childIDs).Scan(&childRows).Error; err == nil {
			for _, cr := range childRows {
				childInfoMap[cr.ID] = struct {
					Name string
					Code string
				}{Name: cr.Name, Code: cr.Code}
			}
		}
	}
	items := make([]agentProfitListItem, 0, len(rows))
	for _, r := range rows {
		if r == nil {
			continue
		}
		recCopy := *r
		if recCopy.IsLeafHop == 0 {
			// P1-1: mask indirect end-user ID AND grandchild source_agent_id on override hops.
			recCopy.SubUserID = 0
			recCopy.SourceAgentID = recCopy.ChildAgentID
			recCopy.PricingSnapshot = scrubOverridePricingSnapshot(recCopy.PricingSnapshot, recCopy.ChildAgentID)
		}
		info := childInfoMap[recCopy.ChildAgentID]
		items = append(items, agentProfitListItem{
			AgentProfitRecord: &recCopy,
			ChildAgentName:    info.Name,
			ChildAgentCode:    info.Code,
		})
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(items)
	common.ApiSuccess(c, pageInfo)
}
