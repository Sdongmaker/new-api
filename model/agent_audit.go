package model

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

type AgentAuditLog struct {
	ID            int64    `json:"id" gorm:"primaryKey"`
	AgentID       int64    `json:"agent_id" gorm:"not null;index:idx_aal_agent_created,priority:1"`
	ActorUserID   int      `json:"actor_user_id" gorm:"not null;index"`
	ActorUsername string   `json:"actor_username" gorm:"type:varchar(64);not null;default:''"`
	ActorRole     string   `json:"actor_role" gorm:"type:varchar(16);not null"`
	Action        string   `json:"action" gorm:"type:varchar(64);not null;index"`
	TargetType    string   `json:"target_type" gorm:"type:varchar(32);not null"`
	TargetID      string   `json:"target_id" gorm:"type:varchar(64);not null;default:''"`
	IP            string   `json:"ip" gorm:"type:varchar(64);not null;default:''"`
	UserAgent     string   `json:"user_agent" gorm:"type:varchar(512);not null;default:''"`
	RequestID     string   `json:"request_id" gorm:"type:varchar(64);not null;default:'';index"`
	BeforeJSON    JSONText `json:"before_json" gorm:"type:text"`
	AfterJSON     JSONText `json:"after_json" gorm:"type:text"`
	CreatedAt     int64    `json:"created_at" gorm:"type:bigint;not null;index:idx_aal_agent_created,priority:2"`
}

func (AgentAuditLog) TableName() string {
	return "agent_audit_logs"
}

var sensitiveAuditFragments = []string{
	"password", "secret", "token", "session", "cookie", "private_key", "recovery", "verification_code",
}

func sanitizeAuditSnapshot(v any) JSONText {
	if v == nil {
		return ""
	}
	raw, err := common.Marshal(v)
	if err != nil {
		return ""
	}
	var decoded any
	if err := common.Unmarshal(raw, &decoded); err != nil {
		return ""
	}
	cleaned := redactSensitiveAuditValue(decoded)
	out, err := common.Marshal(cleaned)
	if err != nil {
		return ""
	}
	return JSONText(string(out))
}

func redactSensitiveAuditValue(val any) any {
	switch typed := val.(type) {
	case map[string]any:
		res := make(map[string]any, len(typed))
		for k, v := range typed {
			lower := strings.ToLower(k)
			sensitive := false
			for _, frag := range sensitiveAuditFragments {
				if strings.Contains(lower, frag) {
					sensitive = true
					break
				}
			}
			if sensitive {
				continue
			}
			res[k] = redactSensitiveAuditValue(v)
		}
		return res
	case []any:
		res := make([]any, len(typed))
		for i := range typed {
			res[i] = redactSensitiveAuditValue(typed[i])
		}
		return res
	default:
		return val
	}
}

type RecordAgentAuditParams struct {
	AgentID       int64
	ActorUserID   int
	ActorUsername string
	ActorRole     string
	Action        string
	TargetType    string
	TargetID      string
	Before        any
	After         any
}

func RecordAgentAuditLog(c *gin.Context, params RecordAgentAuditParams) {
	if DB == nil {
		return
	}
	ip := ""
	ua := ""
	reqID := ""
	if c != nil {
		ip = c.ClientIP()
		ua = c.Request.UserAgent()
		if len(ua) > 512 {
			ua = ua[:512]
		}
		reqID = c.GetString(common.RequestIdKey)
	}
	entry := AgentAuditLog{
		AgentID:       params.AgentID,
		ActorUserID:   params.ActorUserID,
		ActorUsername: params.ActorUsername,
		ActorRole:     defaultOperatorRole(params.ActorRole),
		Action:        params.Action,
		TargetType:    params.TargetType,
		TargetID:      params.TargetID,
		IP:            ip,
		UserAgent:     ua,
		RequestID:     reqID,
		BeforeJSON:    sanitizeAuditSnapshot(params.Before),
		AfterJSON:     sanitizeAuditSnapshot(params.After),
		CreatedAt:     common.GetTimestamp(),
	}
	if err := DB.Create(&entry).Error; err != nil {
		common.SysError(common.LogText("failed to record agent audit log: %s", err.Error()))
	}
}

type AgentAuditFilter struct {
	AgentID        int64
	Action         string
	StartTimestamp int64
	EndTimestamp   int64
}

func ListAgentAuditLogs(filter AgentAuditFilter, startIdx, num int) ([]*AgentAuditLog, int64, error) {
	tx := DB.Model(&AgentAuditLog{})
	if filter.AgentID > 0 {
		tx = tx.Where("agent_id = ?", filter.AgentID)
	}
	if filter.Action != "" {
		tx = tx.Where("action = ?", filter.Action)
	}
	if filter.StartTimestamp > 0 {
		tx = tx.Where("created_at >= ?", filter.StartTimestamp)
	}
	if filter.EndTimestamp > 0 {
		tx = tx.Where("created_at <= ?", filter.EndTimestamp)
	}
	var total int64
	if err := tx.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []*AgentAuditLog
	if err := tx.Order("id desc").Limit(num).Offset(startIdx).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	missingIDSet := make(map[int]struct{})
	for _, row := range rows {
		if row != nil && row.ActorUserID > 0 && strings.TrimSpace(row.ActorUsername) == "" {
			missingIDSet[row.ActorUserID] = struct{}{}
		}
	}
	if len(missingIDSet) > 0 && DB != nil {
		missingIDs := make([]int, 0, len(missingIDSet))
		for id := range missingIDSet {
			missingIDs = append(missingIDs, id)
		}
		var users []User
		if err := DB.Unscoped().Select("id, username").Where("id IN ?", missingIDs).Find(&users).Error; err == nil {
			usernameMap := make(map[int]string, len(users))
			for _, u := range users {
				usernameMap[u.Id] = u.Username
			}
			for _, row := range rows {
				if row != nil && row.ActorUserID > 0 && strings.TrimSpace(row.ActorUsername) == "" {
					row.ActorUsername = usernameMap[row.ActorUserID]
				}
			}
		}
	}
	return rows, total, nil
}
