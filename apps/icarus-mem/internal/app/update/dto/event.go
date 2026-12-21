package dto

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

type EventUpdateRequest struct {
	MemoryUpdateFields
	Content   json.RawMessage `json:"content"`
	TimeText  json.RawMessage `json:"time_text"`
	TimeRange json.RawMessage `json:"time_range"`
}

type EventBatchUpdateItem struct {
	ID string `json:"id"`
	EventUpdateRequest
}

type EventUpdatePlan struct {
	ID           uuid.UUID
	MemoryFields map[string]any
	DetailFields map[string]any
}

type EventUpdateResponse struct {
	Memory memory.MemoryResponse `json:"memory"`
	Event  event.EventResponse   `json:"event"`
}

type EventBatchUpdateResponse struct {
	Items []EventUpdateResponse `json:"items"`
}

func (r EventUpdateRequest) plan(id uuid.UUID, index *int) (EventUpdatePlan, []UpdateIssue) {
	issues := make([]UpdateIssue, 0)
	memFields := r.MemoryUpdateFields.extract("event", index, &issues)
	detailFields := make(map[string]any)

	if len(r.Content) > 0 {
		trimmed := bytes.TrimSpace(r.Content)
		if bytes.Equal(trimmed, []byte("null")) {
			issues = append(issues, UpdateIssue{ObjectType: "event", Index: index, Path: prefixPath(index, "content"), Reason: "content 不能为 null"})
		} else {
			var content string
			if err := json.Unmarshal(trimmed, &content); err != nil || strings.ContainsRune(content, 0) || strings.TrimSpace(content) == "" {
				issues = append(issues, UpdateIssue{ObjectType: "event", Index: index, Path: prefixPath(index, "content"), Reason: "content 必须是非空白且不含 NUL 的字符串"})
			} else {
				detailFields["content"] = strings.TrimSpace(content)
			}
		}
	}
	if v, ok := extractNullableTrimmedString(r.TimeText, "event", index, "time_text", false, &issues); ok {
		detailFields["time_text"] = v
	}
	if v, ok := extractNullableTrimmedString(r.TimeRange, "event", index, "time_range", false, &issues); ok {
		if v != nil {
			s := v.(string)
			if err := event.ValidateTimeRange(&s); err != nil {
				issues = append(issues, UpdateIssue{ObjectType: "event", Index: index, Path: prefixPath(index, "time_range"), Reason: err.Error()})
			} else {
				detailFields["time_range"] = s
			}
		} else {
			detailFields["time_range"] = nil
		}
	}

	if len(issues) == 0 && len(memFields) == 0 && len(detailFields) == 0 {
		issues = append(issues, UpdateIssue{
			ObjectType: "event", Index: index, Path: prefixPath(index, ""),
			Reason: "至少提供一个可更新字段", Suggestion: "提供至少一个合法的元数据或事件内容字段",
		})
	}
	return EventUpdatePlan{ID: id, MemoryFields: memFields, DetailFields: detailFields}, issues
}

func DecodeEventUpdate(id uuid.UUID, reader io.Reader) (*EventUpdatePlan, error) {
	var req EventUpdateRequest
	if err := DecodeSingleObject("event", reader, &req); err != nil {
		return nil, err
	}
	plan, issues := req.plan(id, nil)
	if len(issues) > 0 {
		return nil, ValidationIssuesError(issues, gorm.ErrInvalidData)
	}
	return &plan, nil
}

func DecodeEventBatchUpdate(reader io.Reader) ([]EventUpdatePlan, error) {
	elems, err := DecodeBatchItems("event", reader)
	if err != nil {
		return nil, err
	}
	plans := make([]EventUpdatePlan, len(elems))
	issues := make([]UpdateIssue, 0)
	seen := make(map[uuid.UUID]int, len(elems))
	for i, raw := range elems {
		var item EventBatchUpdateItem
		if err := decodeBatchElementStrict("event", i, raw, &item); err != nil {
			return nil, err
		}
		idx := i
		id, idIssue := decodeBatchItemID("event", i, item.ID, seen)
		if idIssue != nil {
			issues = append(issues, *idIssue)
		}
		plan, itemIssues := item.EventUpdateRequest.plan(id, &idx)
		issues = append(issues, itemIssues...)
		plans[i] = plan
	}
	if len(issues) > 0 {
		return nil, ValidationIssuesError(issues, gorm.ErrInvalidData)
	}
	return plans, nil
}
