package link

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// LinkResponse 显式定义关系响应，不展开端点对象。
type LinkResponse struct {
	ID          uuid.UUID `json:"id"`
	FromKind    string    `json:"from_kind"`
	FromRef     uuid.UUID `json:"from_ref"`
	ToKind      string    `json:"to_kind"`
	ToRef       uuid.UUID `json:"to_ref"`
	Category    string    `json:"category"`
	Description string    `json:"description"`
	Status      string    `json:"status"`
	Source      string    `json:"source"`
	SourceRef   *string   `json:"source_ref"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type LinkListResponse struct {
	Items []LinkResponse `json:"items"`
	Total int64          `json:"total"`
}

func NewLinkResponse(item Link) LinkResponse {
	return LinkResponse{
		ID: item.ID, FromKind: item.FromKind, FromRef: item.FromRef, ToKind: item.ToKind, ToRef: item.ToRef,
		Category: item.Category, Description: item.Description, Status: item.Status,
		Source: item.Source, SourceRef: item.SourceRef, CreatedAt: item.CreatedAt, UpdatedAt: item.UpdatedAt,
	}
}

func linkResponses(items []Link) []LinkResponse {
	data := make([]LinkResponse, 0, len(items))
	for _, item := range items {
		data = append(data, NewLinkResponse(item))
	}
	return data
}

// LinkCreateRequest 只校验本行，不跨表确认端点存在性或类别语义。
type LinkCreateRequest struct {
	ID          json.RawMessage `json:"id" binding:"isdefault"`
	CreatedAt   json.RawMessage `json:"created_at" binding:"isdefault"`
	UpdatedAt   json.RawMessage `json:"updated_at" binding:"isdefault"`
	FromKind    string          `json:"from_kind" binding:"required,oneof=memory channel"`
	FromRef     string          `json:"from_ref" binding:"required,uuid_rfc4122"`
	ToKind      string          `json:"to_kind" binding:"required,oneof=memory channel"`
	ToRef       string          `json:"to_ref" binding:"required,uuid_rfc4122"`
	Category    string          `json:"category" binding:"required,oneof=related identity attribute evolution membership"`
	Description string          `json:"description" binding:"required"`
	Status      string          `json:"status" binding:"omitempty,oneof=active archived deleted"`
	Source      string          `json:"source" binding:"required"`
	SourceRef   *string         `json:"source_ref"`
}

func (r LinkCreateRequest) Model() (*Link, error) {
	if len(r.ID)+len(r.CreatedAt)+len(r.UpdatedAt) > 0 {
		return nil, gorm.ErrInvalidData
	}
	from, err := uuid.Parse(r.FromRef)
	if err != nil {
		return nil, gorm.ErrInvalidData
	}
	to, err := uuid.Parse(r.ToRef)
	if err != nil {
		return nil, gorm.ErrInvalidData
	}
	item := &Link{FromKind: r.FromKind, FromRef: from, ToKind: r.ToKind, ToRef: to, Category: r.Category, Description: r.Description, Status: r.Status, Source: r.Source, SourceRef: r.SourceRef}
	if err := normalizeCreate(item); err != nil {
		return nil, err
	}
	return item, nil
}

// LinkUpdateRequest 用 RawMessage 保留 source_ref 显式 null；其他列不接受 null。
type LinkUpdateRequest struct {
	ID          json.RawMessage `json:"id" binding:"isdefault"`
	CreatedAt   json.RawMessage `json:"created_at" binding:"isdefault"`
	UpdatedAt   json.RawMessage `json:"updated_at" binding:"isdefault"`
	FromKind    json.RawMessage `json:"from_kind"`
	FromRef     json.RawMessage `json:"from_ref"`
	ToKind      json.RawMessage `json:"to_kind"`
	ToRef       json.RawMessage `json:"to_ref"`
	Category    json.RawMessage `json:"category"`
	Description json.RawMessage `json:"description"`
	Status      json.RawMessage `json:"status"`
	Source      json.RawMessage `json:"source"`
	SourceRef   json.RawMessage `json:"source_ref"`
}

func (r LinkUpdateRequest) Fields() (map[string]any, error) {
	if len(r.ID)+len(r.CreatedAt)+len(r.UpdatedAt) > 0 {
		return nil, gorm.ErrInvalidData
	}
	fields := make(map[string]any)
	for key, raw := range map[string]json.RawMessage{"from_kind": r.FromKind, "from_ref": r.FromRef, "to_kind": r.ToKind, "to_ref": r.ToRef, "category": r.Category, "description": r.Description, "status": r.Status, "source": r.Source, "source_ref": r.SourceRef} {
		if len(raw) == 0 {
			continue
		}
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			if key != "source_ref" {
				return nil, gorm.ErrInvalidData
			}
			fields[key] = nil
			continue
		}
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return nil, gorm.ErrInvalidData
		}
		if key == "from_ref" || key == "to_ref" {
			id, err := uuid.Parse(value)
			if err != nil {
				return nil, gorm.ErrInvalidData
			}
			fields[key] = id
		} else {
			fields[key] = value
		}
	}
	return normalizeFields(fields)
}

type LinkIDRequest struct {
	ID string `uri:"id" binding:"required,uuid_rfc4122"`
}

// LinkListRequest 只查询关系自身状态，不连接或过滤端点表。
type LinkListRequest struct {
	IDs    []string `form:"ids" binding:"omitempty,min=1,max=100,unique,dive,uuid_rfc4122"`
	Status string   `form:"status" binding:"omitempty,oneof=active archived deleted"`
	Page   *int     `form:"page" binding:"omitempty,min=1"`
	Limit  *int     `form:"limit" binding:"omitempty,min=1,max=100"`
}

type LinkBatchCreateRequest struct {
	Items []LinkCreateRequest `json:"items" binding:"required,min=1,max=100,dive"`
}
type LinkBatchUpdateItem struct {
	ID string `json:"id" binding:"required,uuid_rfc4122"`
	LinkUpdateRequest
}
type LinkBatchUpdateRequest struct {
	Items []LinkBatchUpdateItem `json:"items" binding:"required,min=1,max=100,unique=ID,dive"`
}
type LinkBatchDeleteRequest struct {
	IDs []string `json:"ids" binding:"required,min=1,max=100,unique,dive,uuid_rfc4122"`
}

func normalizeCreate(item *Link) error {
	if item == nil {
		return gorm.ErrInvalidData
	}
	if item.Status == "" {
		item.Status = "active"
	}
	_, err := normalizeFields(map[string]any{"from_kind": item.FromKind, "from_ref": item.FromRef, "to_kind": item.ToKind, "to_ref": item.ToRef, "category": item.Category, "description": item.Description, "status": item.Status, "source": item.Source, "source_ref": item.SourceRef})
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
		case "from_ref", "to_ref":
			id, ok := value.(uuid.UUID)
			if !ok || id == uuid.Nil {
				return nil, gorm.ErrInvalidData
			}
			values[key] = id
		case "source_ref":
			switch v := value.(type) {
			case nil:
				values[key] = nil
			case string:
				if strings.ContainsRune(v, 0) {
					return nil, gorm.ErrInvalidData
				}
				values[key] = v
			case *string:
				if v == nil {
					values[key] = nil
				} else {
					if strings.ContainsRune(*v, 0) {
						return nil, gorm.ErrInvalidData
					}
					values[key] = *v
				}
			default:
				return nil, gorm.ErrInvalidData
			}
		case "from_kind", "to_kind", "category", "description", "status", "source":
			text, ok := value.(string)
			if !ok || strings.TrimSpace(text) == "" || strings.ContainsRune(text, 0) {
				return nil, gorm.ErrInvalidData
			}
			switch key {
			case "from_kind", "to_kind":
				if text != "memory" && text != "channel" {
					return nil, gorm.ErrInvalidData
				}
			case "category":
				switch text {
				case "related", "identity", "attribute", "evolution", "membership":
				default:
					return nil, gorm.ErrInvalidData
				}
			case "status":
				if !validStatus(text) {
					return nil, gorm.ErrInvalidData
				}
			}
			values[key] = text
		default:
			return nil, fmt.Errorf("%w: 不支持更新字段 %s", gorm.ErrInvalidData, key)
		}
	}
	return values, nil
}

// prepareCreate 只生成关系自己的 UUIDv7，不生成或修改端点。
func prepareCreate(item *Link) error {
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
