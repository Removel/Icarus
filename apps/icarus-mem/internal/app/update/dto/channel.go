package dto

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
)

type ChannelUpdateRequest struct {
	Name        json.RawMessage `json:"name"`
	Description json.RawMessage `json:"description"`
	Status      *string         `json:"status"`
}

type ChannelBatchUpdateItem struct {
	ID string `json:"id"`
	ChannelUpdateRequest
}

type ChannelUpdatePlan struct {
	ID     uuid.UUID
	Fields map[string]any
	Name   *string
	Status *string
}

type ChannelUpdateResponse struct {
	Channel channel.ChannelResponse `json:"channel"`
}

type ChannelBatchUpdateResponse struct {
	Items []ChannelUpdateResponse `json:"items"`
}

func (r ChannelUpdateRequest) plan(id uuid.UUID, index *int) (ChannelUpdatePlan, []UpdateIssue) {
	issues := make([]UpdateIssue, 0)
	fields := make(map[string]any)
	var parsedName, parsedStatus *string

	parseStr := func(raw json.RawMessage, field string) *string {
		if len(raw) == 0 {
			return nil
		}
		trimmed := bytes.TrimSpace(raw)
		if bytes.Equal(trimmed, []byte("null")) {
			issues = append(issues, UpdateIssue{ObjectType: "channel", Index: index, Path: prefixPath(index, field), Reason: field + " 不能为 null"})
			return nil
		}
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil || strings.ContainsRune(s, 0) || strings.TrimSpace(s) == "" {
			issues = append(issues, UpdateIssue{ObjectType: "channel", Index: index, Path: prefixPath(index, field), Reason: field + " 必须是非空白且不含 NUL 的字符串"})
			return nil
		}
		clean := strings.TrimSpace(s)
		fields[field] = clean
		return &clean
	}

	parsedName = parseStr(r.Name, "name")
	parseStr(r.Description, "description")

	if r.Status != nil {
		switch *r.Status {
		case "active", "archived":
			fields["status"] = *r.Status
			s := *r.Status
			parsedStatus = &s
		case "deleted":
			issues = append(issues, UpdateIssue{ObjectType: "channel", Index: index, Path: prefixPath(index, "status"), Reason: "PATCH 不允许将 status 设为 deleted", Suggestion: "软删除请调用 DELETE /api/app/channels"})
		default:
			issues = append(issues, UpdateIssue{ObjectType: "channel", Index: index, Path: prefixPath(index, "status"), Reason: "status 仅支持 active 或 archived"})
		}
	}

	if len(issues) == 0 && len(fields) == 0 {
		issues = append(issues, UpdateIssue{
			ObjectType: "channel", Index: index, Path: prefixPath(index, ""),
			Reason: "至少提供一个可更新字段", Suggestion: "提供 name、description 或 status",
		})
	}
	return ChannelUpdatePlan{ID: id, Fields: fields, Name: parsedName, Status: parsedStatus}, issues
}

func DecodeChannelUpdate(id uuid.UUID, reader io.Reader) (*ChannelUpdatePlan, error) {
	var req ChannelUpdateRequest
	if err := DecodeSingleObject("channel", reader, &req); err != nil {
		return nil, err
	}
	plan, issues := req.plan(id, nil)
	if len(issues) > 0 {
		return nil, ValidationIssuesError(issues, gorm.ErrInvalidData)
	}
	return &plan, nil
}

func DecodeChannelBatchUpdate(reader io.Reader) ([]ChannelUpdatePlan, error) {
	elems, err := DecodeBatchItems("channel", reader)
	if err != nil {
		return nil, err
	}
	plans := make([]ChannelUpdatePlan, len(elems))
	issues := make([]UpdateIssue, 0)
	seen := make(map[uuid.UUID]int, len(elems))
	for i, raw := range elems {
		var item ChannelBatchUpdateItem
		if err := decodeBatchElementStrict("channel", i, raw, &item); err != nil {
			return nil, err
		}
		idx := i
		id, idIssue := decodeBatchItemID("channel", i, item.ID, seen)
		if idIssue != nil {
			issues = append(issues, *idIssue)
		}
		plan, itemIssues := item.ChannelUpdateRequest.plan(id, &idx)
		issues = append(issues, itemIssues...)
		plans[i] = plan
	}
	if len(issues) > 0 {
		return nil, ValidationIssuesError(issues, gorm.ErrInvalidData)
	}
	return plans, nil
}
