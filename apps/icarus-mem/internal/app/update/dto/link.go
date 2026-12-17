package dto

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
)

type LinkUpdateRequest struct {
	Description json.RawMessage `json:"description"`
	Status      *string         `json:"status"`
	Source      json.RawMessage `json:"source"`
	SourceRef   json.RawMessage `json:"source_ref"`
}

type LinkBatchUpdateItem struct {
	ID string `json:"id"`
	LinkUpdateRequest
}

type LinkUpdatePlan struct {
	ID     uuid.UUID
	Fields map[string]any
	Status *string
}

type LinkUpdateResponse struct {
	Link link.LinkResponse `json:"link"`
}

type LinkBatchUpdateResponse struct {
	Items []LinkUpdateResponse `json:"items"`
}

func (r LinkUpdateRequest) plan(id uuid.UUID, index *int) (LinkUpdatePlan, []UpdateIssue) {
	issues := make([]UpdateIssue, 0)
	fields := make(map[string]any)
	var parsedStatus *string

	parseStr := func(raw json.RawMessage, field string) {
		if len(raw) == 0 {
			return
		}
		trimmed := bytes.TrimSpace(raw)
		if bytes.Equal(trimmed, []byte("null")) {
			issues = append(issues, UpdateIssue{ObjectType: "link", Index: index, Path: prefixPath(index, field), Reason: field + " 不能为 null"})
			return
		}
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil || strings.ContainsRune(s, 0) || strings.TrimSpace(s) == "" {
			issues = append(issues, UpdateIssue{ObjectType: "link", Index: index, Path: prefixPath(index, field), Reason: field + " 必须是非空白且不含 NUL 的字符串"})
			return
		}
		fields[field] = strings.TrimSpace(s)
	}

	parseStr(r.Description, "description")
	parseStr(r.Source, "source")

	if len(r.SourceRef) > 0 {
		var val *string
		if err := json.Unmarshal(r.SourceRef, &val); err != nil {
			issues = append(issues, UpdateIssue{ObjectType: "link", Index: index, Path: prefixPath(index, "source_ref"), Reason: "source_ref 必须是字符串或 null"})
		} else if val != nil {
			if strings.ContainsRune(*val, 0) {
				issues = append(issues, UpdateIssue{ObjectType: "link", Index: index, Path: prefixPath(index, "source_ref"), Reason: "source_ref 不能包含 NUL 字符"})
			} else {
				fields["source_ref"] = *val
			}
		} else {
			fields["source_ref"] = nil
		}
	}

	if r.Status != nil {
		switch *r.Status {
		case "active", "archived":
			fields["status"] = *r.Status
			s := *r.Status
			parsedStatus = &s
		case "deleted":
			issues = append(issues, UpdateIssue{ObjectType: "link", Index: index, Path: prefixPath(index, "status"), Reason: "PATCH 不允许将 status 设为 deleted", Suggestion: "软删除请调用 DELETE /api/app/links"})
		default:
			issues = append(issues, UpdateIssue{ObjectType: "link", Index: index, Path: prefixPath(index, "status"), Reason: "status 仅支持 active 或 archived"})
		}
	}

	if len(issues) == 0 && len(fields) == 0 {
		issues = append(issues, UpdateIssue{
			ObjectType: "link", Index: index, Path: prefixPath(index, ""),
			Reason: "至少提供一个可更新字段", Suggestion: "提供 description、status、source 或 source_ref",
		})
	}
	return LinkUpdatePlan{ID: id, Fields: fields, Status: parsedStatus}, issues
}

func DecodeLinkUpdate(id uuid.UUID, reader io.Reader) (*LinkUpdatePlan, error) {
	var req LinkUpdateRequest
	if err := DecodeSingleObject("link", reader, &req); err != nil {
		return nil, err
	}
	plan, issues := req.plan(id, nil)
	if len(issues) > 0 {
		return nil, ValidationIssuesError(issues, gorm.ErrInvalidData)
	}
	return &plan, nil
}

func DecodeLinkBatchUpdate(reader io.Reader) ([]LinkUpdatePlan, error) {
	elems, err := DecodeBatchItems("link", reader)
	if err != nil {
		return nil, err
	}
	plans := make([]LinkUpdatePlan, len(elems))
	issues := make([]UpdateIssue, 0)
	seen := make(map[uuid.UUID]int, len(elems))
	for i, raw := range elems {
		var item LinkBatchUpdateItem
		if err := decodeBatchElementStrict("link", i, raw, &item); err != nil {
			return nil, err
		}
		idx := i
		id, idIssue := decodeBatchItemID("link", i, item.ID, seen)
		if idIssue != nil {
			issues = append(issues, *idIssue)
		}
		plan, itemIssues := item.LinkUpdateRequest.plan(id, &idx)
		issues = append(issues, itemIssues...)
		plans[i] = plan
	}
	if len(issues) > 0 {
		return nil, ValidationIssuesError(issues, gorm.ErrInvalidData)
	}
	return plans, nil
}
