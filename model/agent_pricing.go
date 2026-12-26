package model

import (
	"errors"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const (
	AgentPriceScopeWholesale = "wholesale"
	AgentPriceScopeRetail    = "retail"

	AgentPriceRuleTypeFixedPrice = "fixed_price"
	AgentPriceRuleTypeRatio      = "ratio"
)

type AgentPricingTemplate struct {
	ID                 int64         `json:"id" gorm:"primaryKey"`
	AgentID            int64         `json:"agent_id" gorm:"not null;index:idx_apt_agent;uniqueIndex:uk_apt_agent_name,priority:1"`
	Name               string        `json:"name" gorm:"type:varchar(64);not null;uniqueIndex:uk_apt_agent_name,priority:2"`
	Description        string        `json:"description" gorm:"type:varchar(255);not null;default:''"`
	DefaultMarkupRatio DecimalString `json:"default_markup_ratio" gorm:"type:decimal(18,6);not null;default:1.200000"`
	IsDefault          int           `json:"is_default" gorm:"not null;default:0"`
	Version            int64         `json:"version" gorm:"type:bigint;not null;default:1"`
	CreatedAt          int64         `json:"created_at" gorm:"type:bigint;not null"`
	UpdatedAt          int64         `json:"updated_at" gorm:"type:bigint;not null"`
}

func (AgentPricingTemplate) TableName() string {
	return "agent_pricing_templates"
}

type AgentPriceRule struct {
	ID         int64         `json:"id" gorm:"primaryKey"`
	Scope      string        `json:"scope" gorm:"type:varchar(16);not null;index:idx_apr_agent_scope,priority:2;uniqueIndex:uk_apr_scope_owner_model,priority:1"`
	AgentID    int64         `json:"agent_id" gorm:"not null;index:idx_apr_agent_scope,priority:1;uniqueIndex:uk_apr_scope_owner_model,priority:2"`
	TemplateID int64         `json:"template_id" gorm:"not null;default:0;uniqueIndex:uk_apr_scope_owner_model,priority:3"`
	ModelName  string        `json:"model_name" gorm:"type:varchar(128);not null;uniqueIndex:uk_apr_scope_owner_model,priority:4"`
	RuleType   string        `json:"rule_type" gorm:"type:varchar(16);not null"`
	RuleValue  DecimalString `json:"rule_value" gorm:"type:decimal(18,6);not null"`
	Enabled    int           `json:"enabled" gorm:"not null;default:1"`
	UpdatedBy  int           `json:"updated_by" gorm:"not null;default:0"`
	CreatedAt  int64         `json:"created_at" gorm:"type:bigint;not null"`
	UpdatedAt  int64         `json:"updated_at" gorm:"type:bigint;not null"`
}

func (AgentPriceRule) TableName() string {
	return "agent_price_rules"
}

func ListAgentPricingTemplates(agentID int64) ([]*AgentPricingTemplate, error) {
	var list []*AgentPricingTemplate
	if err := DB.Where("agent_id = ?", agentID).Order("is_default desc, id asc").Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

func GetAgentPricingTemplate(agentID, templateID int64) (*AgentPricingTemplate, error) {
	var tpl AgentPricingTemplate
	if err := DB.Where("id = ? AND agent_id = ?", templateID, agentID).First(&tpl).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAgentPricingTemplateNotFound
		}
		return nil, err
	}
	return &tpl, nil
}

func CreateAgentPricingTemplateTx(agentID int64, name, description string, defaultMarkup decimal.Decimal, isDefault bool) (*AgentPricingTemplate, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, common.NewMessage("Pricing template name is required")
	}
	if defaultMarkup.LessThan(decimal.NewFromInt(1)) || defaultMarkup.GreaterThan(decimal.NewFromInt(100)) {
		return nil, common.NewMessage("Default markup ratio must be between 1 and 100")
	}
	now := common.GetTimestamp()
	var tpl AgentPricingTemplate
	err := DB.Transaction(func(tx *gorm.DB) error {
		if isDefault {
			if err := tx.Model(&AgentPricingTemplate{}).Where("agent_id = ?", agentID).Update("is_default", 0).Error; err != nil {
				return err
			}
		}
		tpl = AgentPricingTemplate{
			AgentID:            agentID,
			Name:               name,
			Description:        strings.TrimSpace(description),
			DefaultMarkupRatio: FormatDecimalString(defaultMarkup),
			IsDefault:          boolInt(isDefault),
			Version:            1,
			CreatedAt:          now,
			UpdatedAt:          now,
		}
		if err := tx.Create(&tpl).Error; err != nil {
			return err
		}
		if isDefault {
			if err := tx.Model(&Agent{}).Where("id = ?", agentID).Update("default_template_id", tpl.ID).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	BumpSyncTopic(SyncTopicAgentPricing)
	if isDefault {
		BumpSyncTopic(SyncTopicAgents)
	}
	return &tpl, nil
}

func UpdateAgentPricingTemplateTx(agentID, templateID int64, name, description string, defaultMarkup decimal.Decimal, isDefault *bool, expectedVersion int64) (*AgentPricingTemplate, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, common.NewMessage("Pricing template name is required")
	}
	if defaultMarkup.LessThan(decimal.NewFromInt(1)) || defaultMarkup.GreaterThan(decimal.NewFromInt(100)) {
		return nil, common.NewMessage("Default markup ratio must be between 1 and 100")
	}
	now := common.GetTimestamp()
	var updated AgentPricingTemplate
	changedDefault := false

	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).Where("id = ? AND agent_id = ?", templateID, agentID).First(&updated).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAgentPricingTemplateNotFound
			}
			return err
		}
		if expectedVersion > 0 && updated.Version != expectedVersion {
			return ErrAgentPricingVersionConflict
		}
		nextDefault := updated.IsDefault
		if isDefault != nil && *isDefault && updated.IsDefault == 0 {
			if err := tx.Model(&AgentPricingTemplate{}).Where("agent_id = ? AND id <> ?", agentID, templateID).Update("is_default", 0).Error; err != nil {
				return err
			}
			nextDefault = 1
			changedDefault = true
		}
		updated.Name = name
		updated.Description = strings.TrimSpace(description)
		updated.DefaultMarkupRatio = FormatDecimalString(defaultMarkup)
		updated.IsDefault = nextDefault
		updated.Version++
		updated.UpdatedAt = now
		if err := tx.Model(&AgentPricingTemplate{}).Where("id = ?", templateID).Updates(map[string]any{
			"name":                 updated.Name,
			"description":          updated.Description,
			"default_markup_ratio": updated.DefaultMarkupRatio,
			"is_default":           updated.IsDefault,
			"version":              updated.Version,
			"updated_at":           updated.UpdatedAt,
		}).Error; err != nil {
			return err
		}
		if changedDefault {
			if err := tx.Model(&Agent{}).Where("id = ?", agentID).Update("default_template_id", templateID).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	BumpSyncTopic(SyncTopicAgentPricing)
	if changedDefault {
		BumpSyncTopic(SyncTopicAgents)
	}
	return &updated, nil
}

func DeleteAgentPricingTemplateTx(agentID, templateID int64) error {
	err := DB.Transaction(func(tx *gorm.DB) error {
		var tpl AgentPricingTemplate
		if err := lockForUpdate(tx).Where("id = ? AND agent_id = ?", templateID, agentID).First(&tpl).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAgentPricingTemplateNotFound
			}
			return err
		}
		if tpl.IsDefault == 1 {
			return ErrAgentPricingTemplateInUse
		}
		var boundCount int64
		if err := tx.Model(&AgentSubUser{}).Where("agent_id = ? AND pricing_template_id = ?", agentID, templateID).Count(&boundCount).Error; err != nil {
			return err
		}
		if boundCount > 0 {
			return ErrAgentPricingTemplateInUse
		}
		if err := tx.Where("scope = ? AND agent_id = ? AND template_id = ?", AgentPriceScopeRetail, agentID, templateID).Delete(&AgentPriceRule{}).Error; err != nil {
			return err
		}
		return tx.Delete(&tpl).Error
	})
	if err != nil {
		return err
	}
	BumpSyncTopic(SyncTopicAgentPricing)
	return nil
}

func ListAgentPriceRules(scope string, agentID, templateID int64) ([]*AgentPriceRule, error) {
	tx := DB.Where("scope = ? AND agent_id = ?", scope, agentID)
	if scope == AgentPriceScopeWholesale {
		tx = tx.Where("template_id = 0")
	} else {
		tx = tx.Where("template_id = ?", templateID)
	}
	var rules []*AgentPriceRule
	if err := tx.Order("model_name asc").Find(&rules).Error; err != nil {
		return nil, err
	}
	return rules, nil
}

func ReplaceAgentPriceRulesTx(scope string, agentID, templateID int64, rules []AgentPriceRule, updatedBy int) error {
	now := common.GetTimestamp()
	if scope == AgentPriceScopeWholesale {
		templateID = 0
	}
	err := DB.Transaction(func(tx *gorm.DB) error {
		if scope == AgentPriceScopeRetail {
			var tpl AgentPricingTemplate
			if err := lockForUpdate(tx).Where("id = ? AND agent_id = ?", templateID, agentID).First(&tpl).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrAgentPricingTemplateNotFound
				}
				return err
			}
			if err := tx.Model(&AgentPricingTemplate{}).Where("id = ?", templateID).Updates(map[string]any{
				"version":    tpl.Version + 1,
				"updated_at": now,
			}).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("scope = ? AND agent_id = ? AND template_id = ?", scope, agentID, templateID).Delete(&AgentPriceRule{}).Error; err != nil {
			return err
		}
		for i := range rules {
			r := rules[i]
			r.ID = 0
			r.Scope = scope
			r.AgentID = agentID
			r.TemplateID = templateID
			r.ModelName = strings.TrimSpace(r.ModelName)
			r.UpdatedBy = updatedBy
			r.CreatedAt = now
			r.UpdatedAt = now
			if err := tx.Create(&r).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	BumpSyncTopic(SyncTopicAgentPricing)
	return nil
}

func BatchBindSubUsersToTemplateTx(agentID, templateID int64, subUserIDs []int) (int64, error) {
	if len(subUserIDs) == 0 {
		return 0, nil
	}
	now := common.GetTimestamp()
	var affected int64
	err := DB.Transaction(func(tx *gorm.DB) error {
		var count int64
		if err := tx.Model(&AgentPricingTemplate{}).Where("id = ? AND agent_id = ?", templateID, agentID).Count(&count).Error; err != nil {
			return err
		}
		if count == 0 {
			return ErrAgentPricingTemplateNotFound
		}
		res := tx.Model(&AgentSubUser{}).
			Where("agent_id = ? AND user_id IN ?", agentID, subUserIDs).
			Updates(map[string]any{
				"pricing_template_id": templateID,
				"updated_at":          now,
			})
		affected = res.RowsAffected
		return res.Error
	})
	return affected, err
}

func CountAgentTemplateBindings(agentID int64) (map[int64]int64, error) {
	var rows []struct {
		PricingTemplateID int64
		Cnt               int64
	}
	if err := DB.Model(&AgentSubUser{}).
		Select("pricing_template_id, COUNT(*) AS cnt").
		Where("agent_id = ?", agentID).
		Group("pricing_template_id").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[int64]int64, len(rows))
	for _, r := range rows {
		out[r.PricingTemplateID] = r.Cnt
	}
	return out, nil
}

// BatchCountRetailRulesByTemplate aggregates retail rule counts per template in a single query.
func BatchCountRetailRulesByTemplate(agentID int64) (map[int64]int64, error) {
	var rows []struct {
		TemplateID int64
		Cnt        int64
	}
	if err := DB.Model(&AgentPriceRule{}).
		Select("template_id, COUNT(*) AS cnt").
		Where("scope = ? AND agent_id = ?", AgentPriceScopeRetail, agentID).
		Group("template_id").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[int64]int64, len(rows))
	for _, r := range rows {
		out[r.TemplateID] = r.Cnt
	}
	return out, nil
}
