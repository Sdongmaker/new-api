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
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(rows)
	common.ApiSuccess(c, pageInfo)
}
