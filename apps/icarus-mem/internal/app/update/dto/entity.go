package dto

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/entity"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

type EntityUpdateRequest struct {
	MemoryUpdateFields
	EntityType json.RawMessage `json:"entity_type"`
	Name       json.RawMessage `json:"name"`
	AttrKey    json.RawMessage `json:"attr_key"`
	AttrValue  json.RawMessage `json:"attr_value"`
}

type EntityBatchUpdateItem struct {
	ID string `json:"id"`
	EntityUpdateRequest
}

type EntityUpdatePlan struct {
	ID           uuid.UUID
	MemoryFields map[string]any
	DetailFields map[string]any
}

type EntityUpdateResponse struct {
	Memory memory.MemoryResponse `json:"memory"`
	Entity entity.EntityResponse `json:"entity"`
}

type EntityBatchUpdateResponse struct {
	Items []EntityUpdateResponse `json:"items"`
}

func (p EntityUpdatePlan) ValidateAgainstNodeType(nodeType string, index *int) *UpdateIssue {
	switch nodeType {
	case "entity":
		if _, bad := p.DetailFields["attr_key"]; bad {
			return &UpdateIssue{ObjectType: "entity", Index: index, Path: prefixPath(index, "attr_key"), Reason: "node_type=entity 不允许设置 attr_key", Suggestion: "仅传 entity_type 或 name"}
		}
		if _, bad := p.DetailFields["attr_value"]; bad {
			return &UpdateIssue{ObjectType: "entity", Index: index, Path: prefixPath(index, "attr_value"), Reason: "node_type=entity 不允许设置 attr_value", Suggestion: "仅传 entity_type 或 name"}
		}
	case "attribute":
		if _, bad := p.DetailFields["entity_type"]; bad {
			return &UpdateIssue{ObjectType: "entity", Index: index, Path: prefixPath(index, "entity_type"), Reason: "node_type=attribute 不允许设置 entity_type", Suggestion: "仅传 attr_key 或 attr_value"}
		}
		if _, bad := p.DetailFields["name"]; bad {
			return &UpdateIssue{ObjectType: "entity", Index: index, Path: prefixPath(index, "name"), Reason: "node_type=attribute 不允许设置 name", Suggestion: "仅传 attr_key 或 attr_value"}
		}
	default:
		return &UpdateIssue{ObjectType: "entity", Index: index, Path: prefixPath(index, "node_type"), Reason: "实体 node_type 非法"}
	}
	return nil
}

func (r EntityUpdateRequest) plan(id uuid.UUID, index *int) (EntityUpdatePlan, []UpdateIssue) {
	issues := make([]UpdateIssue, 0)
	memFields := r.MemoryUpdateFields.extract("entity", index, &issues)
	detailFields := make(map[string]any)

	parseNonBlankStrField := func(raw json.RawMessage, field string) {
		if len(raw) == 0 {
			return
		}
		trimmed := bytes.TrimSpace(raw)
		if bytes.Equal(trimmed, []byte("null")) {
			issues = append(issues, UpdateIssue{ObjectType: "entity", Index: index, Path: prefixPath(index, field), Reason: field + " 不能为 null"})
			return
		}
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil || strings.ContainsRune(s, 0) || strings.TrimSpace(s) == "" {
			issues = append(issues, UpdateIssue{ObjectType: "entity", Index: index, Path: prefixPath(index, field), Reason: field + " 必须是非空白且不含 NUL 的字符串"})
			return
		}
		detailFields[field] = strings.TrimSpace(s)
	}

	parseNonBlankStrField(r.EntityType, "entity_type")
	parseNonBlankStrField(r.Name, "name")
	parseNonBlankStrField(r.AttrKey, "attr_key")

	if len(r.AttrValue) > 0 {
		if !json.Valid(r.AttrValue) {
			issues = append(issues, UpdateIssue{ObjectType: "entity", Index: index, Path: prefixPath(index, "attr_value"), Reason: "attr_value 必须是合法 JSON"})
		} else if jsonValueHasNUL(r.AttrValue) {
			issues = append(issues, UpdateIssue{ObjectType: "entity", Index: index, Path: prefixPath(index, "attr_value"), Reason: "attr_value 不能包含 NUL 字符"})
		} else {
			detailFields["attr_value"] = datatypes.JSON(bytes.TrimSpace(r.AttrValue))
		}
	}

	if len(issues) == 0 && len(memFields) == 0 && len(detailFields) == 0 {
		issues = append(issues, UpdateIssue{
			ObjectType: "entity", Index: index, Path: prefixPath(index, ""),
			Reason: "至少提供一个可更新字段", Suggestion: "提供至少一个合法的元数据或实体/属性字段",
		})
	}
	return EntityUpdatePlan{ID: id, MemoryFields: memFields, DetailFields: detailFields}, issues
}

func jsonValueHasNUL(raw []byte) bool {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return false
	}
	var walk func(any) bool
	walk = func(val any) bool {
		switch t := val.(type) {
		case string:
			return strings.ContainsRune(t, 0)
		case []any:
			for _, item := range t {
				if walk(item) {
					return true
				}
			}
		case map[string]any:
			for k, item := range t {
				if strings.ContainsRune(k, 0) || walk(item) {
					return true
				}
			}
		}
		return false
	}
	return walk(v)
}

func DecodeEntityUpdate(id uuid.UUID, reader io.Reader) (*EntityUpdatePlan, error) {
	var req EntityUpdateRequest
	if err := DecodeSingleObject("entity", reader, &req); err != nil {
		return nil, err
	}
	plan, issues := req.plan(id, nil)
	if len(issues) > 0 {
		return nil, ValidationIssuesError(issues, gorm.ErrInvalidData)
	}
	return &plan, nil
}

func DecodeEntityBatchUpdate(reader io.Reader) ([]EntityUpdatePlan, error) {
	elems, err := DecodeBatchItems("entity", reader)
	if err != nil {
		return nil, err
	}
	plans := make([]EntityUpdatePlan, len(elems))
	issues := make([]UpdateIssue, 0)
	seen := make(map[uuid.UUID]int, len(elems))
	for i, raw := range elems {
		var item EntityBatchUpdateItem
		if err := decodeBatchElementStrict("entity", i, raw, &item); err != nil {
			return nil, err
		}
		idx := i
		id, idIssue := decodeBatchItemID("entity", i, item.ID, seen)
		if idIssue != nil {
			issues = append(issues, *idIssue)
		}
		plan, itemIssues := item.EntityUpdateRequest.plan(id, &idx)
		issues = append(issues, itemIssues...)
		plans[i] = plan
	}
	if len(issues) > 0 {
		return nil, ValidationIssuesError(issues, gorm.ErrInvalidData)
	}
	return plans, nil
}
