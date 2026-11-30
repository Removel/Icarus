package dto

import (
	"bytes"
	"encoding/json"
	"strings"

	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/entity"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

// EntityCreateRequest 用 NodeType 区分实体本体与属性，两组语义字段互斥。
// 实体和属性不限于人物；没有统一初始层级策略，因此 Tier 由写入方明确提供。
// AttrValue 漏传表示 SQL NULL；显式 null 是合法的属性 JSON 值，不能混淆。
type EntityCreateRequest struct {
	NodeType    string          `json:"node_type"`
	EntityType  *string         `json:"entity_type"`
	Name        *string         `json:"name"`
	AttrKey     *string         `json:"attr_key"`
	AttrValue   json.RawMessage `json:"attr_value"`
	Tier        string          `json:"tier"`
	Importance  *float32        `json:"importance"`
	SourceTrust *float32        `json:"source_trust"`
	Source      string          `json:"source"`
	SourceRef   *string         `json:"source_ref"`
	DecayDays   json.RawMessage `json:"decay_days"`
	Embedding   json.RawMessage `json:"embedding"`
}

type EntityCreateBatchRequest struct {
	Items []EntityCreateRequest `json:"items"`
}

type EntityCreateResponse struct {
	Memory memory.MemoryResponse `json:"memory"`
	Entity entity.EntityResponse `json:"entity"`
}

type EntityCreateBatchResponse struct {
	Items []EntityCreateResponse `json:"items"`
}

func (r EntityCreateRequest) Models() (*memory.Memory, *entity.Entity, error) {
	issues := make([]CreateIssue, 0)
	add := func(path, reason, suggestion string) {
		issues = append(issues, CreateIssue{ObjectType: "entity", Path: path, Reason: reason, Suggestion: suggestion})
	}
	nonblank := func(value *string) bool { return value != nil && strings.TrimSpace(*value) != "" }
	switch r.NodeType {
	case "entity":
		if !nonblank(r.EntityType) {
			add("entity_type", "实体本体必须提供非空白的实体分类", "填写人物、圈层、账号、物品等分类，不要求固定枚举")
		}
		if !nonblank(r.Name) {
			add("name", "实体本体必须提供非空白名称", "填写实体的名称或展示名")
		}
		if r.AttrKey != nil {
			add("attr_key", "实体本体不能混入属性键", "属性应单独创建为 node_type=attribute 的记录")
		}
		if len(r.AttrValue) > 0 {
			add("attr_value", "实体本体不能混入属性值；JSON null 也不是 SQL NULL", "省略 attr_value，属性值放在独立的 attribute 记录中")
		}
	case "attribute":
		if r.EntityType != nil {
			add("entity_type", "属性记录不能使用实体分类字段", "省略 entity_type，用 attr_key 描述属性名称")
		}
		if r.Name != nil {
			add("name", "属性记录不能使用实体名称字段", "省略 name，用 attr_key 和 attr_value 描述属性")
		}
		if !nonblank(r.AttrKey) {
			add("attr_key", "属性记录必须提供非空白属性键", "填写这项可独立变化事实的标识")
		}
		if len(r.AttrValue) == 0 {
			add("attr_value", "属性记录必须显式提供属性值，漏传不等于 JSON null", "提供有效 JSON；0、false、空字符串、容器和 null 都可作为值")
		} else if !json.Valid(r.AttrValue) {
			add("attr_value", "属性值必须是有效 JSON", "提供 JSON 字符串、数值、布尔值、数组、对象或 null")
		} else {
			// 使用 Number 保留 JSON 数值范围，不把大数错误解码为 float64。
			decoder := json.NewDecoder(bytes.NewReader(r.AttrValue))
			decoder.UseNumber()
			var value any
			if err := decoder.Decode(&value); err != nil || attributeContainsNUL(value) {
				add("attr_value", "属性 JSON 的字符串或键不能包含 NUL 字符", "移除 JSON 字符串和对象键中的 NUL 字符")
			}
		}
	default:
		add("node_type", "必须明确区分实体本体或属性记录", "提供 entity 或 attribute")
	}
	if r.Tier != "short" && r.Tier != "mid" && r.Tier != "long" {
		add("tier", "必须显式提供记忆层级", "根据实体或属性的用途提供 short、mid 或 long")
	}
	metadataRequest := memory.MemoryCreateRequest{
		Kind: "entity", Tier: r.Tier, Importance: r.Importance, SourceTrust: r.SourceTrust,
		Source: r.Source, SourceRef: r.SourceRef, DecayDays: r.DecayDays, Embedding: r.Embedding,
	}
	issues = append(issues, validateCreateMetadata(metadataRequest)...)
	for _, field := range []struct {
		path  string
		value *string
	}{
		{"entity_type", r.EntityType}, {"name", r.Name}, {"attr_key", r.AttrKey},
	} {
		if field.value != nil && strings.ContainsRune(*field.value, 0) {
			add(field.path, "文本不能包含 NUL 字符", "移除不可存储的 NUL 字符")
		}
	}
	if len(issues) > 0 {
		return nil, nil, &CreateError{Stage: "validate", Outcome: "not_applied", Issues: issues, Cause: gorm.ErrInvalidData}
	}
	metadata, err := metadataRequest.Model()
	if err != nil {
		return nil, nil, &CreateError{
			Stage: "validate", Outcome: "not_applied", Cause: gorm.ErrInvalidData,
			Issues: []CreateIssue{{ObjectType: "entity", Path: "", Reason: "元数据转换失败，请检查评分、衰减与向量格式"}},
		}
	}
	metadata.Status = "active"
	return metadata, &entity.Entity{NodeType: r.NodeType, EntityType: r.EntityType, Name: r.Name, AttrKey: r.AttrKey, AttrValue: datatypes.JSON(r.AttrValue)}, nil
}

func attributeContainsNUL(value any) bool {
	switch v := value.(type) {
	case string:
		return strings.ContainsRune(v, 0)
	case []any:
		for _, item := range v {
			if attributeContainsNUL(item) {
				return true
			}
		}
	case map[string]any:
		for key, item := range v {
			if strings.ContainsRune(key, 0) || attributeContainsNUL(item) {
				return true
			}
		}
	}
	return false
}
