package rule

import (
	"encoding/json"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// RuleResponse 显式定义单表响应，不暴露持久化模型。
type RuleResponse struct {
	MemoryID  uuid.UUID `json:"memory_id"`
	Content   string    `json:"content"`
	Condition *string   `json:"condition"`
}

type RuleListResponse struct {
	Items []RuleResponse `json:"items"`
	Total int64          `json:"total"`
}

type RuleBatchCreateResponse struct {
	Items []RuleResponse `json:"items"`
}

func NewRuleResponse(item Rule) RuleResponse {
	return RuleResponse{MemoryID: item.MemoryID, Content: item.Content, Condition: item.Condition}
}

func ruleResponses(items []Rule) []RuleResponse {
	data := make([]RuleResponse, 0, len(items))
	for _, item := range items {
		data = append(data, NewRuleResponse(item))
	}
	return data
}

// RuleCreateRequest 只包含规则单表字段，主键必须由调用方提供。
type RuleCreateRequest struct {
	MemoryID  string  `json:"memory_id" binding:"required,uuid_rfc4122"`
	Content   string  `json:"content" binding:"required"`
	Condition *string `json:"condition"`
}

func (r RuleCreateRequest) Model() (*Rule, error) {
	id, err := uuid.Parse(r.MemoryID)
	if err != nil || id == uuid.Nil {
		return nil, gorm.ErrInvalidData
	}
	return &Rule{MemoryID: id, Content: r.Content, Condition: r.Condition}, nil
}

// RuleUpdateRequest 原始 JSON 区分未传与显式 null，不允许修改共享主键。
type RuleUpdateRequest struct {
	MemoryID  json.RawMessage `json:"memory_id" binding:"isdefault"`
	Content   json.RawMessage `json:"content"`
	Condition json.RawMessage `json:"condition"`
}

func (r RuleUpdateRequest) Fields() (map[string]any, error) {
	if len(r.MemoryID) != 0 {
		return nil, gorm.ErrInvalidData
	}
	fields := make(map[string]any)
	for key, raw := range map[string]json.RawMessage{"content": r.Content, "condition": r.Condition} {
		if len(raw) == 0 {
			continue
		}
		var value any
		if err := json.Unmarshal(raw, &value); err != nil {
			return nil, gorm.ErrInvalidData
		}
		fields[key] = value
	}
	if len(fields) == 0 {
		return nil, gorm.ErrInvalidData
	}
	return fields, nil
}

// RuleIDRequest 绑定共享主键路径。
type RuleIDRequest struct {
	ID string `uri:"id" binding:"required,uuid_rfc4122"`
}

// RuleListRequest 支持重复 ids 参数；按 ID 获取与分页不能混用。
type RuleListRequest struct {
	IDs   []string `form:"ids" binding:"omitempty,min=1,max=100,dive,uuid_rfc4122"`
	Page  *int     `form:"page" binding:"omitempty,min=1"`
	Limit *int     `form:"limit" binding:"omitempty,min=1,max=100"`
}

type RuleBatchCreateRequest struct {
	Items []RuleCreateRequest `json:"items" binding:"required,min=1,max=100,dive"`
}

type RuleBatchUpdateItem struct {
	ID string `json:"id" binding:"required,uuid_rfc4122"`
	RuleUpdateRequest
}

type RuleBatchUpdateRequest struct {
	Items []RuleBatchUpdateItem `json:"items" binding:"required,min=1,max=100,dive"`
}

type RuleBatchDeleteRequest struct {
	IDs []string `json:"ids" binding:"required,min=1,max=100,dive,uuid_rfc4122"`
}

// parseIDs 按解析后的 UUID 去重，避免大小写等价的文本重复执行操作。
func parseIDs(values []string) ([]uuid.UUID, error) {
	ids := make([]uuid.UUID, 0, len(values))
	seen := make(map[uuid.UUID]bool, len(values))
	for _, value := range values {
		id, err := uuid.Parse(value)
		if err != nil || id == uuid.Nil {
			return nil, gorm.ErrInvalidData
		}
		if !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	return ids, nil
}
