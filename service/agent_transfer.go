package service

import (
	"github.com/QuantumNous/new-api/model"
)

// TransferAgentSubUserQuota executes an idempotent, deadlock-free quota transfer
// or recall between an agent and one of its sub-users.
func TransferAgentSubUserQuota(agentID int64, subUserID int, action string, amount int64, idempotencyKey string, operatorUserID int, remark string) (*model.AgentLedger, bool, error) {
	return model.TransferAgentSubUserQuotaTx(agentID, subUserID, action, amount, idempotencyKey, operatorUserID, remark)
}
