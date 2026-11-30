package channel

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// ChannelResponse 显式定义主题响应，不包含成员或关系。
type ChannelResponse struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type ChannelListResponse struct {
	Items []ChannelResponse `json:"items"`
	Total int64             `json:"total"`
}

func NewChannelResponse(item Channel) ChannelResponse {
	return ChannelResponse{
		ID: item.ID, Name: item.Name, Description: item.Description, Status: item.Status,
		CreatedAt: item.CreatedAt, UpdatedAt: item.UpdatedAt,
	}
}

func channelResponses(items []Channel) []ChannelResponse {
	data := make([]ChannelResponse, 0, len(items))
	for _, item := range items {
		data = append(data, NewChannelResponse(item))
	}
	return data
}

// ChannelCreateRequest 不接受客户端指定主键或写入时间。
type ChannelCreateRequest struct {
	ID          json.RawMessage `json:"id" binding:"isdefault"`
	CreatedAt   json.RawMessage `json:"created_at" binding:"isdefault"`
	UpdatedAt   json.RawMessage `json:"updated_at" binding:"isdefault"`
	Name        string          `json:"name" binding:"required"`
	Description string          `json:"description" binding:"required"`
	Status      string          `json:"status" binding:"omitempty,oneof=active archived deleted"`
}

func (r ChannelCreateRequest) Model() (*Channel, error) {
	if len(r.ID)+len(r.CreatedAt)+len(r.UpdatedAt) > 0 {
		return nil, gorm.ErrInvalidData
	}
	item := &Channel{Name: r.Name, Description: r.Description, Status: r.Status}
	if err := normalizeCreate(item); err != nil {
		return nil, err
	}
	return item, nil
}

// ChannelUpdateRequest 用原始 JSON 区分省略和 null；三个可更新字段均不可为 null。
type ChannelUpdateRequest struct {
	ID          json.RawMessage `json:"id" binding:"isdefault"`
	CreatedAt   json.RawMessage `json:"created_at" binding:"isdefault"`
	UpdatedAt   json.RawMessage `json:"updated_at" binding:"isdefault"`
	Name        json.RawMessage `json:"name"`
	Description json.RawMessage `json:"description"`
	Status      json.RawMessage `json:"status"`
}

func (r ChannelUpdateRequest) Fields() (map[string]any, error) {
	if len(r.ID)+len(r.CreatedAt)+len(r.UpdatedAt) > 0 {
		return nil, gorm.ErrInvalidData
	}
	fields := make(map[string]any)
	for key, raw := range map[string]json.RawMessage{"name": r.Name, "description": r.Description, "status": r.Status} {
		if len(raw) == 0 {
			continue
		}
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return nil, gorm.ErrInvalidData
		}
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return nil, gorm.ErrInvalidData
		}
		fields[key] = value
	}
	return normalizeFields(fields)
}

type ChannelIDRequest struct {
	ID string `uri:"id" binding:"required,uuid_rfc4122"`
}

// ChannelListRequest 默认为 active，显式 status 可查看归档或软删除记录。
type ChannelListRequest struct {
	IDs    []string `form:"ids" binding:"omitempty,min=1,max=100,unique,dive,uuid_rfc4122"`
	Status string   `form:"status" binding:"omitempty,oneof=active archived deleted"`
	Page   *int     `form:"page" binding:"omitempty,min=1"`
	Limit  *int     `form:"limit" binding:"omitempty,min=1,max=100"`
}

type ChannelBatchCreateRequest struct {
	Items []ChannelCreateRequest `json:"items" binding:"required,min=1,max=100,dive"`
}
type ChannelBatchUpdateItem struct {
	ID string `json:"id" binding:"required,uuid_rfc4122"`
	ChannelUpdateRequest
}
type ChannelBatchUpdateRequest struct {
	Items []ChannelBatchUpdateItem `json:"items" binding:"required,min=1,max=100,unique=ID,dive"`
}
type ChannelBatchDeleteRequest struct {
	IDs []string `json:"ids" binding:"required,min=1,max=100,unique,dive,uuid_rfc4122"`
}

func normalizeCreate(item *Channel) error {
	if item == nil {
		return gorm.ErrInvalidData
	}
	if item.Status == "" {
		item.Status = "active"
	}
	_, err := normalizeFields(map[string]any{"name": item.Name, "description": item.Description, "status": item.Status})
	return err
}

func validStatus(status string) bool {
	return status == "active" || status == "archived" || status == "deleted"
}

func normalizeFields(fields map[string]any) (map[string]any, error) {
	if len(fields) == 0 {
		return nil, gorm.ErrInvalidData
	}
	values := make(map[string]any, len(fields))
	for key, value := range fields {
		switch key {
		case "name", "description", "status":
			text, ok := value.(string)
			if !ok || strings.TrimSpace(text) == "" || strings.ContainsRune(text, 0) || (key == "status" && !validStatus(text)) {
				return nil, gorm.ErrInvalidData
			}
			values[key] = text
		default:
			return nil, fmt.Errorf("%w: 不支持更新字段 %s", gorm.ErrInvalidData, key)
		}
	}
	return values, nil
}

// prepareCreate 只在应用侧生成 UUIDv7，不能由数据库替代。
func prepareCreate(item *Channel) error {
	if err := normalizeCreate(item); err != nil {
		return err
	}
	if item.ID == uuid.Nil {
		id, err := uuid.NewV7()
		if err != nil {
			return err
		}
		item.ID = id
	} else if item.ID.Version() != 7 {
		return gorm.ErrInvalidData
	}
	return nil
}
