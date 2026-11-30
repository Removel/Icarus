package knowledge

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"gorm.io/gorm"
)

// KnowledgeResponse 显式定义登记行响应，不包含文件正文或关联对象。
type KnowledgeResponse struct {
	MemoryID         uuid.UUID `json:"memory_id"`
	Title            string    `json:"title"`
	Description      string    `json:"description"`
	Tags             []string  `json:"tags"`
	DocumentPath     string    `json:"document_path"`
	DocumentRevision string    `json:"document_revision"`
	ContentHash      string    `json:"content_hash"`
}

type KnowledgeListResponse struct {
	Items []KnowledgeResponse `json:"items"`
	Total int64               `json:"total"`
}

func NewKnowledgeResponse(item Knowledge) KnowledgeResponse {
	return KnowledgeResponse{
		MemoryID: item.MemoryID, Title: item.Title, Description: item.Description, Tags: []string(item.Tags),
		DocumentPath: item.DocumentPath, DocumentRevision: item.DocumentRevision, ContentHash: item.ContentHash,
	}
}

func knowledgeResponses(items []Knowledge) []KnowledgeResponse {
	data := make([]KnowledgeResponse, 0, len(items))
	for _, item := range items {
		data = append(data, NewKnowledgeResponse(item))
	}
	return data
}

// KnowledgeCreateRequest 使用既有记忆的共享主键，不在此生成身份。
type KnowledgeCreateRequest struct {
	MemoryID         string   `json:"memory_id" binding:"required,uuid_rfc4122"`
	Title            string   `json:"title" binding:"required"`
	Description      string   `json:"description" binding:"required"`
	Tags             []string `json:"tags"`
	DocumentPath     string   `json:"document_path" binding:"required"`
	DocumentRevision string   `json:"document_revision" binding:"required"`
	ContentHash      string   `json:"content_hash" binding:"required"`
}

// Model 只做本行的基础校验，不确认 memory、文件、提交或正文指纹存在。
func (r KnowledgeCreateRequest) Model() (*Knowledge, error) {
	id, err := uuid.Parse(r.MemoryID)
	if err != nil {
		return nil, gorm.ErrInvalidData
	}
	item := &Knowledge{MemoryID: id, Title: r.Title, Description: r.Description, Tags: pq.StringArray(r.Tags), DocumentPath: r.DocumentPath, DocumentRevision: r.DocumentRevision, ContentHash: r.ContentHash}
	if err := normalizeCreate(item); err != nil {
		return nil, err
	}
	return item, nil
}

// KnowledgeUpdateRequest 用原始 JSON 区分省略、null 和空值；非空列不接受 null。
type KnowledgeUpdateRequest struct {
	MemoryID         json.RawMessage `json:"memory_id" binding:"isdefault"`
	ID               json.RawMessage `json:"id" binding:"isdefault"`
	CreatedAt        json.RawMessage `json:"created_at" binding:"isdefault"`
	UpdatedAt        json.RawMessage `json:"updated_at" binding:"isdefault"`
	Title            json.RawMessage `json:"title"`
	Description      json.RawMessage `json:"description"`
	Tags             json.RawMessage `json:"tags"`
	DocumentPath     json.RawMessage `json:"document_path"`
	DocumentRevision json.RawMessage `json:"document_revision"`
	ContentHash      json.RawMessage `json:"content_hash"`
}

// Fields 只包含显式提供的白名单字段，不使用结构体零值更新。
func (r KnowledgeUpdateRequest) Fields() (map[string]any, error) {
	if len(r.MemoryID)+len(r.ID)+len(r.CreatedAt)+len(r.UpdatedAt) > 0 {
		return nil, gorm.ErrInvalidData
	}
	fields := make(map[string]any)
	for key, raw := range map[string]json.RawMessage{"title": r.Title, "description": r.Description, "tags": r.Tags, "document_path": r.DocumentPath, "document_revision": r.DocumentRevision, "content_hash": r.ContentHash} {
		if len(raw) == 0 {
			continue
		}
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return nil, gorm.ErrInvalidData
		}
		if key == "tags" {
			var tags []string
			var entries []json.RawMessage
			if err := json.Unmarshal(raw, &entries); err != nil {
				return nil, gorm.ErrInvalidData
			}
			for _, entry := range entries {
				if bytes.Equal(bytes.TrimSpace(entry), []byte("null")) {
					return nil, gorm.ErrInvalidData
				}
			}
			if err := json.Unmarshal(raw, &tags); err != nil {
				return nil, gorm.ErrInvalidData
			}
			fields[key] = tags
		} else {
			var value string
			if err := json.Unmarshal(raw, &value); err != nil {
				return nil, gorm.ErrInvalidData
			}
			fields[key] = value
		}
	}
	return normalizeFields(fields)
}

// KnowledgeIDRequest 绑定路径中的共享主键。
type KnowledgeIDRequest struct {
	ID string `uri:"id" binding:"required,uuid_rfc4122"`
}

// KnowledgeListRequest 支持重复 ids 查询参数；否则按页读取登记行，不连接 memory。
type KnowledgeListRequest struct {
	IDs   []string `form:"ids" binding:"omitempty,min=1,max=100,unique,dive,uuid_rfc4122"`
	Page  *int     `form:"page" binding:"omitempty,min=1"`
	Limit *int     `form:"limit" binding:"omitempty,min=1,max=100"`
}

type KnowledgeBatchCreateRequest struct {
	Items []KnowledgeCreateRequest `json:"items" binding:"required,min=1,max=100,dive"`
}
type KnowledgeBatchUpdateItem struct {
	ID string `json:"id" binding:"required,uuid_rfc4122"`
	KnowledgeUpdateRequest
}
type KnowledgeBatchUpdateRequest struct {
	Items []KnowledgeBatchUpdateItem `json:"items" binding:"required,min=1,max=100,unique=ID,dive"`
}
type KnowledgeBatchDeleteRequest struct {
	IDs []string `json:"ids" binding:"required,min=1,max=100,unique,dive,uuid_rfc4122"`
}

func normalizeCreate(item *Knowledge) error {
	if item == nil || item.MemoryID == uuid.Nil {
		return gorm.ErrInvalidData
	}
	fields, err := normalizeFields(map[string]any{"title": item.Title, "description": item.Description, "tags": item.Tags, "document_path": item.DocumentPath, "document_revision": item.DocumentRevision, "content_hash": item.ContentHash})
	if err != nil {
		return err
	}
	item.Title = fields["title"].(string)
	item.Description = fields["description"].(string)
	item.Tags = fields["tags"].(pq.StringArray)
	item.DocumentPath = fields["document_path"].(string)
	item.DocumentRevision = fields["document_revision"].(string)
	item.ContentHash = fields["content_hash"].(string)
	return nil
}

// 仅接受十六进制提交标识，不固定 40 位，也不声称已查验 Git 对象。
var revisionPattern = regexp.MustCompile(`^[0-9a-fA-F]+$`)

func normalizeFields(fields map[string]any) (map[string]any, error) {
	if len(fields) == 0 {
		return nil, gorm.ErrInvalidData
	}
	values := make(map[string]any, len(fields))
	for key, value := range fields {
		switch key {
		case "title", "description", "document_path", "document_revision", "content_hash":
			text, ok := value.(string)
			if !ok || strings.TrimSpace(text) == "" || strings.ContainsRune(text, 0) {
				return nil, fmt.Errorf("%w: %s 必须是非空字符串", gorm.ErrInvalidData, key)
			}
			if key == "document_path" {
				// 同时拒绝 Windows 绝对路径和反斜线，避免后续解释路径时产生差异。
				if text != strings.TrimSpace(text) || strings.ContainsAny(text, "\\:") || path.IsAbs(text) {
					return nil, gorm.ErrInvalidData
				}
				clean := path.Clean(text)
				if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
					return nil, gorm.ErrInvalidData
				}
				text = clean
			}
			if key == "document_revision" && !revisionPattern.MatchString(text) {
				return nil, gorm.ErrInvalidData
			}
			if key == "content_hash" && strings.IndexFunc(text, unicode.IsSpace) >= 0 {
				return nil, gorm.ErrInvalidData
			}
			values[key] = text
		case "tags":
			var tags []string
			switch v := value.(type) {
			case []string:
				tags = v
			case pq.StringArray:
				tags = []string(v)
			default:
				return nil, gorm.ErrInvalidData
			}
			clean := make(pq.StringArray, 0, len(tags))
			seen := make(map[string]bool, len(tags))
			for _, tag := range tags {
				tag = strings.TrimSpace(tag)
				if strings.ContainsRune(tag, 0) {
					return nil, gorm.ErrInvalidData
				}
				if tag != "" && !seen[tag] {
					clean = append(clean, tag)
					seen[tag] = true
				}
			}
			values[key] = clean
		default:
			return nil, fmt.Errorf("%w: 不支持更新字段 %s", gorm.ErrInvalidData, key)
		}
	}
	return values, nil
}
