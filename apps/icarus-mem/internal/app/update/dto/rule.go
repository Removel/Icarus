package dto

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/rule"
)

type RuleUpdateRequest struct {
	MemoryUpdateFields
	Content   json.RawMessage `json:"content"`
	Condition json.RawMessage `json:"condition"`
}

type RuleBatchUpdateItem struct {
	ID string `json:"id"`
	RuleUpdateRequest
}

type RuleUpdatePlan struct {
	ID           uuid.UUID
	MemoryFields map[string]any
	DetailFields map[string]any
}

type RuleUpdateResponse struct {
	Memory memory.MemoryResponse `json:"memory"`
	Rule   rule.RuleResponse     `json:"rule"`
}

type RuleBatchUpdateResponse struct {
	Items []RuleUpdateResponse `json:"items"`
}

func (r RuleUpdateRequest) plan(id uuid.UUID, index *int) (RuleUpdatePlan, []UpdateIssue) {
	issues := make([]UpdateIssue, 0)
	memFields := r.MemoryUpdateFields.extract("rule", index, &issues)
	detailFields := make(map[string]any)

	if len(r.Content) > 0 {
		trimmed := bytes.TrimSpace(r.Content)
		if bytes.Equal(trimmed, []byte("null")) {
			issues = append(issues, UpdateIssue{ObjectType: "rule", Index: index, Path: prefixPath(index, "content"), Reason: "content 不能为 null"})
		} else {
			var content string
			if err := json.Unmarshal(trimmed, &content); err != nil || strings.ContainsRune(content, 0) || strings.TrimSpace(content) == "" {
				issues = append(issues, UpdateIssue{ObjectType: "rule", Index: index, Path: prefixPath(index, "content"), Reason: "content 必须是非空白且不含 NUL 的字符串"})
			} else {
				detailFields["content"] = strings.TrimSpace(content)
			}
		}
	}
	if v, ok := extractNullableTrimmedString(r.Condition, "rule", index, "condition", true, &issues); ok {
		if v == nil || strings.TrimSpace(v.(string)) == "" {
			detailFields["condition"] = nil
		} else {
			detailFields["condition"] = v
		}
	}

	if len(issues) == 0 && len(memFields) == 0 && len(detailFields) == 0 {
		issues = append(issues, UpdateIssue{
			ObjectType: "rule", Index: index, Path: prefixPath(index, ""),
			Reason: "至少提供一个可更新字段", Suggestion: "提供至少一个合法的元数据或规则内容字段",
		})
	}
	return RuleUpdatePlan{ID: id, MemoryFields: memFields, DetailFields: detailFields}, issues
}

func DecodeRuleUpdate(id uuid.UUID, reader io.Reader) (*RuleUpdatePlan, error) {
	var req RuleUpdateRequest
	if err := DecodeSingleObject("rule", reader, &req); err != nil {
		return nil, err
	}
	plan, issues := req.plan(id, nil)
	if len(issues) > 0 {
		return nil, ValidationIssuesError(issues, gorm.ErrInvalidData)
	}
	return &plan, nil
}

func DecodeRuleBatchUpdate(reader io.Reader) ([]RuleUpdatePlan, error) {
	elems, err := DecodeBatchItems("rule", reader)
	if err != nil {
		return nil, err
	}
	plans := make([]RuleUpdatePlan, len(elems))
	issues := make([]UpdateIssue, 0)
	seen := make(map[uuid.UUID]int, len(elems))
	for i, raw := range elems {
		var item RuleBatchUpdateItem
		if err := decodeBatchElementStrict("rule", i, raw, &item); err != nil {
			return nil, err
		}
		idx := i
		id, idIssue := decodeBatchItemID("rule", i, item.ID, seen)
		if idIssue != nil {
			issues = append(issues, *idIssue)
		}
		plan, itemIssues := item.RuleUpdateRequest.plan(id, &idx)
		issues = append(issues, itemIssues...)
		plans[i] = plan
	}
	if len(issues) > 0 {
		return nil, ValidationIssuesError(issues, gorm.ErrInvalidData)
	}
	return plans, nil
}
