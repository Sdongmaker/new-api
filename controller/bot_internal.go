package controller

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

type botWalletAdjustRequest struct {
	UserID         int    `json:"user_id"`
	Action         string `json:"action"`
	Quota          *int64 `json:"quota"`
	ExpectedQuota  *int64 `json:"expected_quota"`
	IdempotencyKey string `json:"idempotency_key"`
	Remark         string `json:"remark"`
	Source         string `json:"source"`
}

type botGrantQuotaRequest struct {
	UserID         int    `json:"user_id"`
	Quota          *int64 `json:"quota"`
	IdempotencyKey string `json:"idempotency_key"`
	Remark         string `json:"remark"`
	Source         string `json:"source"`
}

// BotInternalLookupUsers handles GET /api/internal/bot/users/lookup.
func BotInternalLookupUsers(c *gin.Context) {
	keyword := c.Query("keyword")
	matchBy := c.Query("match_by")

	res, err := model.LookupBotInternalUsers(keyword, matchBy)
	if err != nil {
		writeBotInternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    res,
	})
}

// BotInternalAdjustWallet handles POST /api/internal/bot/wallet/adjust.
func BotInternalAdjustWallet(c *gin.Context) {
	var req botWalletAdjustRequest
	if err := decodeBotInternalJSON(c, &req); err != nil {
		writeBotInternalError(c, err)
		return
	}
	executeBotWalletAdjust(c, req)
}

// BotInternalGrantQuota handles POST /api/internal/bot/grant-quota as a
// convenience alias delegating to action="grant".
func BotInternalGrantQuota(c *gin.Context) {
	var req botGrantQuotaRequest
	if err := decodeBotInternalJSON(c, &req); err != nil {
		writeBotInternalError(c, err)
		return
	}
	executeBotWalletAdjust(c, botWalletAdjustRequest{
		UserID:         req.UserID,
		Action:         model.BotWalletActionGrant,
		Quota:          req.Quota,
		IdempotencyKey: req.IdempotencyKey,
		Remark:         req.Remark,
		Source:         req.Source,
	})
}

func executeBotWalletAdjust(c *gin.Context, req botWalletAdjustRequest) {
	if req.Quota == nil {
		writeBotInternalError(c, &model.BotInternalError{
			HTTPStatus: http.StatusBadRequest,
			Code:       model.BotCodeInvalidParameters,
			Message:    "quota 必填且必须为整数",
		})
		return
	}

	result, err := model.AdjustBotInternalWalletTx(model.BotInternalAdjustParams{
		UserID:         req.UserID,
		Action:         req.Action,
		Quota:          *req.Quota,
		ExpectedQuota:  req.ExpectedQuota,
		IdempotencyKey: req.IdempotencyKey,
		Remark:         req.Remark,
		Source:         req.Source,
		ClientIP:       c.ClientIP(),
		RequestID:      c.GetString(common.RequestIdKey),
	})
	if err != nil {
		writeBotInternalError(c, err)
		return
	}

	if !result.IdempotentReplay {
		recordBotWalletAudit(c, result)
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    result,
	})
}

func recordBotWalletAudit(c *gin.Context, result *model.BotInternalAdjustResult) {
	actorUsername := "bot:" + result.Source
	if result.AccountType == model.BotAccountTypeLevel1Agent {
		model.RecordAgentAuditLog(c, model.RecordAgentAuditParams{
			AgentID:       result.AgentID,
			ActorUserID:   0,
			ActorUsername: actorUsername,
			ActorRole:     "system",
			Action:        "agent.fund",
			TargetType:    "agent",
			TargetID:      strconv.FormatInt(result.AgentID, 10),
			Before: map[string]any{
				"quota": result.BeforeQuota,
			},
			After: map[string]any{
				"operation_id":      result.OperationID,
				"idempotency_key":   result.IdempotencyKey,
				"action":            result.Action,
				"requested_quota":   result.RequestedQuota,
				"before_quota":      result.BeforeQuota,
				"after_quota":       result.AfterQuota,
				"delta_quota":       result.DeltaQuota,
				"agent_ledger_id":   result.AgentLedgerID,
				"agent_ledger_type": result.AgentLedgerType,
				"source":            result.Source,
				"remark":            result.Remark,
			},
		})
		return
	}

	if result.AccountType == model.BotAccountTypeMainUser && model.LOG_DB != nil {
		auditAction := "user.quota_override"
		switch result.Action {
		case model.BotWalletActionGrant:
			auditAction = "user.quota_add"
		case model.BotWalletActionDeduct:
			auditAction = "user.quota_subtract"
		}
		params := model.AuditFields{
			"target_user_id":  result.UserID,
			"target_username": result.Username,
			"action":          result.Action,
			"requested_quota": result.RequestedQuota,
			"from":            result.BeforeQuota,
			"to":              result.AfterQuota,
			"delta":           result.DeltaQuota,
			"idempotency_key": result.IdempotencyKey,
			"source":          result.Source,
		}
		if result.Action != model.BotWalletActionSet {
			params["quota"] = result.RequestedQuota
		}
		if result.Remark != "" {
			params["remark"] = result.Remark
		}
		adminInfo := &model.AuditAdminInfo{
			AdminID:       0,
			AdminUsername: actorUsername,
			AdminRole:     0,
			AuthMethod:    "bot_secret",
		}
		content := auditContentEN(auditAction, params)
		operation := model.AuditOperation{Action: auditAction, Params: params}
		model.RecordLogWithAdminInfo(result.UserID, model.LogTypeTopup, content, adminInfo, &operation, c)
		model.RecordOperationAuditLog(
			result.UserID,
			common.RoleRootUser,
			content,
			c.ClientIP(),
			auditAction,
			params,
			adminInfo,
			&model.AuditRequestInfo{
				Method:  c.Request.Method,
				Route:   c.FullPath(),
				Path:    c.FullPath(),
				Status:  http.StatusOK,
				Success: true,
			},
			c,
		)
	}
}

func decodeBotInternalJSON(c *gin.Context, dst any) error {
	if c.Request.Body == nil {
		return &model.BotInternalError{
			HTTPStatus: http.StatusBadRequest,
			Code:       model.BotCodeInvalidParameters,
			Message:    "请求体不能为空",
		}
	}
	if err := common.DecodeJson(c.Request.Body, dst); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			return &model.BotInternalError{
				HTTPStatus: http.StatusRequestEntityTooLarge,
				Code:       "BODY_TOO_LARGE",
				Message:    "请求体超过最大长度限制",
			}
		}
		return &model.BotInternalError{
			HTTPStatus: http.StatusBadRequest,
			Code:       model.BotCodeInvalidParameters,
			Message:    "参数不合法：请求体 JSON 格式错误",
		}
	}
	return nil
}

func writeBotInternalError(c *gin.Context, err error) {
	var botErr *model.BotInternalError
	if errors.As(err, &botErr) {
		body := gin.H{
			"success": false,
			"code":    botErr.Code,
			"message": botErr.Message,
		}
		if len(botErr.Data) > 0 {
			body["data"] = botErr.Data
		}
		c.JSON(botErr.HTTPStatus, body)
		return
	}
	common.SysError(common.LogText("bot internal api error: %v", err))
	c.JSON(http.StatusInternalServerError, gin.H{
		"success": false,
		"code":    "INTERNAL_ERROR",
		"message": "内部服务异常，请稍后重试",
	})
}
