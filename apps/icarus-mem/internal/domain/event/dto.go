package event

import (
	"encoding/json"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// EventResponse 显式定义单表响应，不暴露持久化模型。
type EventResponse struct {
	MemoryID  uuid.UUID `json:"memory_id"`
	Content   string    `json:"content"`
	TimeText  *string   `json:"time_text"`
	TimeRange *string   `json:"time_range"`
}

type EventListResponse struct {
	Items []EventResponse `json:"items"`
	Total int64           `json:"total"`
}

type EventBatchCreateResponse struct {
	Items []EventResponse `json:"items"`
}

func NewEventResponse(item Event) EventResponse {
	return EventResponse{MemoryID: item.MemoryID, Content: item.Content, TimeText: item.TimeText, TimeRange: item.TimeRange}
}

func eventResponses(items []Event) []EventResponse {
	data := make([]EventResponse, 0, len(items))
	for _, item := range items {
		data = append(data, NewEventResponse(item))
	}
	return data
}

// EventCreateRequest 只包含事件单表字段，主键必须由调用方提供。
type EventCreateRequest struct {
	MemoryID  string  `json:"memory_id" binding:"required,uuid_rfc4122"`
	Content   string  `json:"content" binding:"required"`
	TimeText  *string `json:"time_text"`
	TimeRange *string `json:"time_range"`
}

func (r EventCreateRequest) Model() (*Event, error) {
	id, err := uuid.Parse(r.MemoryID)
	if err != nil || id == uuid.Nil {
		return nil, gorm.ErrInvalidData
	}
	return &Event{MemoryID: id, Content: r.Content, TimeText: r.TimeText, TimeRange: r.TimeRange}, nil
}

// EventUpdateRequest 原始 JSON 区分未传与显式 null，不允许修改共享主键。
type EventUpdateRequest struct {
	MemoryID  json.RawMessage `json:"memory_id" binding:"isdefault"`
	Content   json.RawMessage `json:"content"`
	TimeText  json.RawMessage `json:"time_text"`
	TimeRange json.RawMessage `json:"time_range"`
}

func (r EventUpdateRequest) Fields() (map[string]any, error) {
	if len(r.MemoryID) != 0 {
		return nil, gorm.ErrInvalidData
	}
	fields := make(map[string]any)
	for key, raw := range map[string]json.RawMessage{"content": r.Content, "time_text": r.TimeText, "time_range": r.TimeRange} {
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

// EventIDRequest 绑定共享主键路径。
type EventIDRequest struct {
	ID string `uri:"id" binding:"required,uuid_rfc4122"`
}

// EventListRequest 支持重复 ids 参数；按 ID 获取与分页不能混用。
type EventListRequest struct {
	IDs   []string `form:"ids" binding:"omitempty,min=1,max=100,dive,uuid_rfc4122"`
	Page  *int     `form:"page" binding:"omitempty,min=1"`
	Limit *int     `form:"limit" binding:"omitempty,min=1,max=100"`
}

type EventBatchCreateRequest struct {
	Items []EventCreateRequest `json:"items" binding:"required,min=1,max=100,dive"`
}

type EventBatchUpdateItem struct {
	ID string `json:"id" binding:"required,uuid_rfc4122"`
	EventUpdateRequest
}

type EventBatchUpdateRequest struct {
	Items []EventBatchUpdateItem `json:"items" binding:"required,min=1,max=100,dive"`
}

type EventBatchDeleteRequest struct {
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
