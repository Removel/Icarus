package dto

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

type KnowledgeUpdateRequest struct {
	MemoryUpdateFields
	Title       json.RawMessage `json:"title"`
	Description json.RawMessage `json:"description"`
	Tags        json.RawMessage `json:"tags"`
}

type KnowledgeBatchUpdateItem struct {
	ID string `json:"id"`
	KnowledgeUpdateRequest
}

type KnowledgeUpdatePlan struct {
	ID           uuid.UUID
	MemoryFields map[string]any
	DetailFields map[string]any
}

type KnowledgeUpdateResponse struct {
	Memory    memory.MemoryResponse       `json:"memory"`
	Knowledge knowledge.KnowledgeResponse `json:"knowledge"`
}

type KnowledgeBatchUpdateResponse struct {
	Items []KnowledgeUpdateResponse `json:"items"`
}

func (r KnowledgeUpdateRequest) plan(id uuid.UUID, index *int, hasFile bool) (KnowledgeUpdatePlan, []UpdateIssue) {
	issues := make([]UpdateIssue, 0)
	memFields := r.MemoryUpdateFields.extract("knowledge", index, &issues)
	detailFields := make(map[string]any)

	parseStr := func(raw json.RawMessage, field string) {
		if len(raw) == 0 {
			return
		}
		trimmed := bytes.TrimSpace(raw)
		if bytes.Equal(trimmed, []byte("null")) {
			issues = append(issues, UpdateIssue{ObjectType: "knowledge", Index: index, Path: prefixPath(index, field), Reason: field + " 不能为 null"})
			return
		}
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil || strings.ContainsRune(s, 0) || strings.TrimSpace(s) == "" {
			issues = append(issues, UpdateIssue{ObjectType: "knowledge", Index: index, Path: prefixPath(index, field), Reason: field + " 必须是非空白且不含 NUL 的字符串"})
			return
		}
		detailFields[field] = strings.TrimSpace(s)
	}

	parseStr(r.Title, "title")
	parseStr(r.Description, "description")

	if len(r.Tags) > 0 {
		trimmed := bytes.TrimSpace(r.Tags)
		if bytes.Equal(trimmed, []byte("null")) {
			issues = append(issues, UpdateIssue{ObjectType: "knowledge", Index: index, Path: prefixPath(index, "tags"), Reason: "tags 不能为 null", Suggestion: "省略该字段或传入 []"})
		} else {
			var tags []string
			if err := json.Unmarshal(trimmed, &tags); err != nil {
				issues = append(issues, UpdateIssue{ObjectType: "knowledge", Index: index, Path: prefixPath(index, "tags"), Reason: "tags 必须是字符串数组"})
			} else {
				clean := make([]string, 0, len(tags))
				seen := make(map[string]bool, len(tags))
				for _, t := range tags {
					if strings.ContainsRune(t, 0) {
						issues = append(issues, UpdateIssue{ObjectType: "knowledge", Index: index, Path: prefixPath(index, "tags"), Reason: "tags 不能包含 NUL 字符"})
						break
					}
					trimmedTag := strings.TrimSpace(t)
					if trimmedTag != "" && !seen[trimmedTag] {
						seen[trimmedTag] = true
						clean = append(clean, trimmedTag)
					}
				}
				detailFields["tags"] = clean
			}
		}
	}

	if len(issues) == 0 && !hasFile && len(memFields) == 0 && len(detailFields) == 0 {
		issues = append(issues, UpdateIssue{
			ObjectType: "knowledge", Index: index, Path: prefixPath(index, ""),
			Reason: "至少提供一个可更新字段或上传新文件", Suggestion: "提供至少一个合法的元数据/知识字段，或上传替换文件",
		})
	}
	return KnowledgeUpdatePlan{ID: id, MemoryFields: memFields, DetailFields: detailFields}, issues
}

func DecodeKnowledgeUpdate(id uuid.UUID, reader io.Reader, hasFile bool) (*KnowledgeUpdatePlan, error) {
	if reader == nil {
		if !hasFile {
			return nil, MissingArgError("knowledge", "", "缺少更新内容", io.EOF)
		}
		return &KnowledgeUpdatePlan{ID: id, MemoryFields: map[string]any{}, DetailFields: map[string]any{}}, nil
	}
	var req KnowledgeUpdateRequest
	if err := DecodeSingleObject("knowledge", reader, &req); err != nil {
		return nil, err
	}
	plan, issues := req.plan(id, nil, hasFile)
	if len(issues) > 0 {
		return nil, ValidationIssuesError(issues, gorm.ErrInvalidData)
	}
	return &plan, nil
}

func DecodeKnowledgeBatchUpdate(reader io.Reader) ([]KnowledgeUpdatePlan, error) {
	elems, err := DecodeBatchItems("knowledge", reader)
	if err != nil {
		return nil, err
	}
	plans := make([]KnowledgeUpdatePlan, len(elems))
	issues := make([]UpdateIssue, 0)
	seen := make(map[uuid.UUID]int, len(elems))
	for i, raw := range elems {
		var item KnowledgeBatchUpdateItem
		if err := decodeBatchElementStrict("knowledge", i, raw, &item); err != nil {
			return nil, err
		}
		idx := i
		id, idIssue := decodeBatchItemID("knowledge", i, item.ID, seen)
		if idIssue != nil {
			issues = append(issues, *idIssue)
		}
		plan, itemIssues := item.KnowledgeUpdateRequest.plan(id, &idx, false)
		issues = append(issues, itemIssues...)
		plans[i] = plan
	}
	if len(issues) > 0 {
		return nil, ValidationIssuesError(issues, gorm.ErrInvalidData)
	}
	return plans, nil
}
