package entity

import (
	"encoding/json"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// EntityResponse 显式定义单表响应，不暴露持久化模型。
type EntityResponse struct {
	MemoryID   uuid.UUID       `json:"memory_id"`
	NodeType   string          `json:"node_type"`
	EntityType *string         `json:"entity_type"`
	Name       *string         `json:"name"`
	AttrKey    *string         `json:"attr_key"`
	AttrValue  json.RawMessage `json:"attr_value"`
}

type EntityListResponse struct {
	Items []EntityResponse `json:"items"`
	Total int64            `json:"total"`
}

type EntityBatchCreateResponse struct {
	Items []EntityResponse `json:"items"`
}

func NewEntityResponse(item Entity) EntityResponse {
	return EntityResponse{
		MemoryID: item.MemoryID, NodeType: item.NodeType, EntityType: item.EntityType,
		Name: item.Name, AttrKey: item.AttrKey, AttrValue: json.RawMessage(item.AttrValue),
	}
}

func entityResponses(items []Entity) []EntityResponse {
	data := make([]EntityResponse, 0, len(items))
	for _, item := range items {
		data = append(data, NewEntityResponse(item))
	}
	return data
}

// EntityCreateRequest 的 attr_value 使用原始 JSON，缺失为 SQL NULL，显式 null 为 JSON null。
type EntityCreateRequest struct {
	MemoryID   string          `json:"memory_id" binding:"required,uuid_rfc4122"`
	NodeType   string          `json:"node_type" binding:"required,oneof=entity attribute"`
	EntityType *string         `json:"entity_type"`
	Name       *string         `json:"name"`
	AttrKey    *string         `json:"attr_key"`
	AttrValue  json.RawMessage `json:"attr_value"`
}

// Model 仅做传输类型转换，字段语义由 service 校验。
func (r EntityCreateRequest) Model() (*Entity, error) {
	id, err := uuid.Parse(r.MemoryID)
	if err != nil || id == uuid.Nil {
		return nil, gorm.ErrInvalidData
	}
	return &Entity{MemoryID: id, NodeType: r.NodeType, EntityType: r.EntityType, Name: r.Name, AttrKey: r.AttrKey, AttrValue: datatypes.JSON(r.AttrValue)}, nil
}

// EntityUpdateRequest 区分未传与显式 null；共享主键不可修改。
type EntityUpdateRequest struct {
	MemoryID   json.RawMessage `json:"memory_id" binding:"isdefault"`
	NodeType   json.RawMessage `json:"node_type"`
	EntityType json.RawMessage `json:"entity_type"`
	Name       json.RawMessage `json:"name"`
	AttrKey    json.RawMessage `json:"attr_key"`
	AttrValue  json.RawMessage `json:"attr_value"`
}

func (r EntityUpdateRequest) Fields() (map[string]any, error) {
	if len(r.MemoryID) != 0 {
		return nil, gorm.ErrInvalidData
	}
	fields := make(map[string]any)
	for key, raw := range map[string]json.RawMessage{"node_type": r.NodeType, "entity_type": r.EntityType, "name": r.Name, "attr_key": r.AttrKey} {
		if len(raw) == 0 {
			continue
		}
		var value any
		if err := json.Unmarshal(raw, &value); err != nil {
			return nil, gorm.ErrInvalidData
		}
		fields[key] = value
	}
	if len(r.AttrValue) != 0 {
		if !json.Valid(r.AttrValue) {
			return nil, gorm.ErrInvalidData
		}
		fields["attr_value"] = datatypes.JSON(r.AttrValue)
	}
	if len(fields) == 0 {
		return nil, gorm.ErrInvalidData
	}
	return fields, nil
}

// EntityIDRequest 绑定共享主键路径。
type EntityIDRequest struct {
	ID string `uri:"id" binding:"required,uuid_rfc4122"`
}

// EntityListRequest 支持重复 ids 参数；按 ID 获取与分页不能混用。
type EntityListRequest struct {
	IDs   []string `form:"ids" binding:"omitempty,min=1,max=100,dive,uuid_rfc4122"`
	Page  *int     `form:"page" binding:"omitempty,min=1"`
	Limit *int     `form:"limit" binding:"omitempty,min=1,max=100"`
}

type EntityBatchCreateRequest struct {
	Items []EntityCreateRequest `json:"items" binding:"required,min=1,max=100,dive"`
}

type EntityBatchUpdateItem struct {
	ID string `json:"id" binding:"required,uuid_rfc4122"`
	EntityUpdateRequest
}

type EntityBatchUpdateRequest struct {
	Items []EntityBatchUpdateItem `json:"items" binding:"required,min=1,max=100,dive"`
}

type EntityBatchDeleteRequest struct {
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
