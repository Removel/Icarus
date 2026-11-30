package memory

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/pgvector/pgvector-go"
)

// MemoryResponse 显式定义元数据响应，不直接序列化持久化模型。
type MemoryResponse struct {
	ID          uuid.UUID        `json:"id"`
	Kind        string           `json:"kind"`
	Status      string           `json:"status"`
	Tier        string           `json:"tier"`
	Importance  float32          `json:"importance"`
	SourceTrust float32          `json:"source_trust"`
	Source      string           `json:"source"`
	SourceRef   *string          `json:"source_ref"`
	DecayDays   *float32         `json:"decay_days"`
	LastUsedAt  *time.Time       `json:"last_used_at"`
	UseCount    int32            `json:"use_count"`
	CreatedAt   time.Time        `json:"created_at"`
	UpdatedAt   time.Time        `json:"updated_at"`
	Embedding   *pgvector.Vector `json:"embedding"`
}

type MemoryListResponse struct {
	Items []MemoryResponse `json:"items"`
	Total int64            `json:"total"`
}

func NewMemoryResponse(item Memory) MemoryResponse {
	return MemoryResponse{
		ID: item.ID, Kind: item.Kind, Status: item.Status, Tier: item.Tier,
		Importance: item.Importance, SourceTrust: item.SourceTrust, Source: item.Source,
		SourceRef: item.SourceRef, DecayDays: item.DecayDays, LastUsedAt: item.LastUsedAt,
		UseCount: item.UseCount, CreatedAt: item.CreatedAt, UpdatedAt: item.UpdatedAt, Embedding: item.Embedding,
	}
}

func memoryResponses(items []Memory) []MemoryResponse {
	data := make([]MemoryResponse, 0, len(items))
	for _, item := range items {
		data = append(data, NewMemoryResponse(item))
	}
	return data
}

// MemoryCreateRequest 是新建记忆元数据的请求，不包含副表正文或服务端生成的字段。
// 评分使用指针，区分缺失与合法的 0；衰减配置必须明确传正数或 null。
type MemoryCreateRequest struct {
	Kind        string          `json:"kind" binding:"required,oneof=entity event rule knowledge"`
	Tier        string          `json:"tier" binding:"required,oneof=short mid long"`
	Importance  *float32        `json:"importance" binding:"required,gte=0,lte=1"`
	SourceTrust *float32        `json:"source_trust" binding:"required,gte=0,lte=1"`
	Source      string          `json:"source" binding:"required"`
	SourceRef   *string         `json:"source_ref"`
	DecayDays   json.RawMessage `json:"decay_days" binding:"required"`
	Embedding   json.RawMessage `json:"embedding"`
}

// Validate 补充 binding 标签不能表达的空白和可空值校验。
func (r MemoryCreateRequest) Validate() error {
	if strings.TrimSpace(r.Source) == "" {
		return errors.New("source 不能全为空白")
	}
	if err := ValidateDecayDays(r.DecayDays); err != nil {
		return err
	}
	return ValidateEmbedding(r.Embedding)
}

// Model 将单表新建请求转为元数据；不自动创建副表或生成 embedding。
func (r MemoryCreateRequest) Model() (*Memory, error) {
	if r.Importance == nil || r.SourceTrust == nil || len(r.DecayDays) == 0 {
		return nil, errors.New("缺少评分或衰减配置")
	}
	if err := r.Validate(); err != nil {
		return nil, err
	}
	item := &Memory{
		Kind: r.Kind, Tier: r.Tier, Importance: *r.Importance, SourceTrust: *r.SourceTrust,
		Source: r.Source, SourceRef: r.SourceRef,
	}
	if err := json.Unmarshal(r.DecayDays, &item.DecayDays); err != nil {
		return nil, err
	}
	if len(r.Embedding) > 0 {
		var values []float32
		if err := json.Unmarshal(r.Embedding, &values); err != nil {
			return nil, err
		}
		if values != nil {
			vector := pgvector.NewVector(values)
			item.Embedding = &vector
		}
	}
	return item, nil
}

// MemoryUpdateRequest 仅包含可修改字段，未传字段保持原值。
// RawMessage 区分字段未传与显式 null；Kind 仅用于拒绝原地改类请求。
type MemoryUpdateRequest struct {
	Kind        json.RawMessage `json:"kind" binding:"isdefault"`
	Status      *string         `json:"status" binding:"omitempty,oneof=active archived deleted"`
	Tier        *string         `json:"tier" binding:"omitempty,oneof=short mid long"`
	Importance  *float32        `json:"importance" binding:"omitempty,gte=0,lte=1"`
	SourceTrust *float32        `json:"source_trust" binding:"omitempty,gte=0,lte=1"`
	Source      *string         `json:"source"`
	SourceRef   json.RawMessage `json:"source_ref"`
	DecayDays   json.RawMessage `json:"decay_days"`
	Embedding   json.RawMessage `json:"embedding"`
}

// Validate 拒绝空更新，并校验允许显式清空的字段。
func (r MemoryUpdateRequest) Validate() error {
	if r.Status == nil && r.Tier == nil && r.Importance == nil && r.SourceTrust == nil &&
		r.Source == nil && len(r.SourceRef) == 0 && len(r.DecayDays) == 0 && len(r.Embedding) == 0 {
		return errors.New("至少提供一个可更新字段")
	}
	if r.Source != nil && strings.TrimSpace(*r.Source) == "" {
		return errors.New("source 不能全为空白")
	}
	if len(r.SourceRef) > 0 {
		var value *string
		if err := json.Unmarshal(r.SourceRef, &value); err != nil {
			return errors.New("source_ref 必须是字符串或 null")
		}
	}
	if err := ValidateDecayDays(r.DecayDays); err != nil {
		return err
	}
	return ValidateEmbedding(r.Embedding)
}

// Fields 转换为 repo 的部分更新参数，保留零值和显式 NULL，不包含未传字段。
func (r MemoryUpdateRequest) Fields() (map[string]any, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	fields := make(map[string]any)
	if r.Status != nil {
		fields["status"] = *r.Status
	}
	if r.Tier != nil {
		fields["tier"] = *r.Tier
	}
	if r.Importance != nil {
		fields["importance"] = *r.Importance
	}
	if r.SourceTrust != nil {
		fields["source_trust"] = *r.SourceTrust
	}
	if r.Source != nil {
		fields["source"] = *r.Source
	}
	for column, raw := range map[string]json.RawMessage{"source_ref": r.SourceRef, "decay_days": r.DecayDays} {
		if len(raw) > 0 {
			var value any
			if err := json.Unmarshal(raw, &value); err != nil {
				return nil, err
			}
			fields[column] = value
		}
	}
	if len(r.Embedding) > 0 {
		var vector []float32
		if err := json.Unmarshal(r.Embedding, &vector); err != nil {
			return nil, err
		}
		if vector == nil {
			fields["embedding"] = nil
		} else {
			fields["embedding"] = pgvector.NewVector(vector)
		}
	}
	return fields, nil
}

// MemoryIDRequest 绑定单条操作的路径参数。
type MemoryIDRequest struct {
	ID string `uri:"id" binding:"required,uuid_rfc4122"`
}

// MemoryListRequest 使用重复查询参数批量获取：?ids=UUID1&ids=UUID2。
// 未提供 ids 时用于列表查询；分页默认值留给后续业务层处理。
type MemoryListRequest struct {
	IDs    []string `form:"ids" binding:"omitempty,min=1,max=100,unique,dive,uuid_rfc4122"`
	Kind   string   `form:"kind" binding:"omitempty,oneof=entity event rule knowledge"`
	Status string   `form:"status" binding:"omitempty,oneof=active archived deleted"`
	Tier   string   `form:"tier" binding:"omitempty,oneof=short mid long"`
	Page   *int     `form:"page" binding:"omitempty,min=1"`
	Limit  *int     `form:"limit" binding:"omitempty,min=1,max=100"`
}

// MemoryBatchCreateRequest 对每个新建条目执行同样的 binding 校验，单次最多 100 条。
type MemoryBatchCreateRequest struct {
	Items []MemoryCreateRequest `json:"items" binding:"required,min=1,max=100,dive"`
}

// MemoryBatchUpdateItem 携带目标 ID 和该条目的部分更新字段。
type MemoryBatchUpdateItem struct {
	ID string `json:"id" binding:"required,uuid_rfc4122"`
	MemoryUpdateRequest
}

// MemoryBatchUpdateRequest 限制批量大小，禁止同一批次重复更新相同 ID。
type MemoryBatchUpdateRequest struct {
	Items []MemoryBatchUpdateItem `json:"items" binding:"required,min=1,max=100,unique=ID,dive"`
}

// MemoryBatchDeleteRequest 必须明确列出 ID，不支持无条件批量删除。
type MemoryBatchDeleteRequest struct {
	IDs []string `json:"ids" binding:"required,min=1,max=100,unique,dive,uuid_rfc4122"`
}

// ValidateDecayDays 校验显式衰减值；是否允许漏传由具体请求决定。
func ValidateDecayDays(raw json.RawMessage) error {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil
	}
	var value float32
	if err := json.Unmarshal(raw, &value); err != nil || value <= 0 {
		return errors.New("decay_days 必须是有限正数或 null")
	}
	return nil
}

// ValidateEmbedding 校验可空数值数组，不推断模型或向量维度。
func ValidateEmbedding(raw json.RawMessage) error {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil
	}
	var elements []json.RawMessage
	if err := json.Unmarshal(raw, &elements); err != nil || len(elements) == 0 {
		return errors.New("embedding 必须是非空数值数组或 null")
	}
	for _, element := range elements {
		var value *float32
		if err := json.Unmarshal(element, &value); err != nil || value == nil {
			return errors.New("embedding 的元素必须是有限数值")
		}
	}
	return nil
}
