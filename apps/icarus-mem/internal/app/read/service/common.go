// Package service 编排只读记忆聚合、浅召回、统一复合重排搜索及图关系/演化链检索。
package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/read/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/entity"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/rule"
)

type hydratedDetail struct {
	Detail  any
	TextDoc string
}

func unavailableRead(objectType, reason string) error {
	det := &dto.ReadError{
		Stage: "begin", Outcome: "not_applied", Cause: gorm.ErrInvalidDB,
		Issues: []dto.ReadIssue{{
			ObjectType: objectType,
			Reason:     reason,
			Suggestion: "确认数据库与存储服务配置可用后重试",
		}},
	}
	return apperr.WithDetails(apperr.New(apperr.CodeServiceUnavailable, "未配置数据服务", gorm.ErrInvalidDB), det)
}

func memoryNotFoundErr(path, reason string) error {
	det := &dto.ReadError{
		Stage: "query", Outcome: "not_applied", Cause: gorm.ErrRecordNotFound,
		Issues: []dto.ReadIssue{{ObjectType: "memory", Path: path, Reason: reason}},
	}
	return apperr.WithDetails(apperr.New(apperr.CodeMemoryNotFound, "记忆不存在", gorm.ErrRecordNotFound), det)
}

func channelNotFoundErr(path, reason string) error {
	det := &dto.ReadError{
		Stage: "query", Outcome: "not_applied", Cause: gorm.ErrRecordNotFound,
		Issues: []dto.ReadIssue{{ObjectType: "channel", Path: path, Reason: reason}},
	}
	return apperr.WithDetails(apperr.New(apperr.CodeResourceNotFound, "资源不存在", gorm.ErrRecordNotFound), det)
}

func chunkUUIDs(ids []uuid.UUID, size int) [][]uuid.UUID {
	if len(ids) == 0 {
		return nil
	}
	chunks := make([][]uuid.UUID, 0, (len(ids)+size-1)/size)
	for start := 0; start < len(ids); start += size {
		end := start + size
		if end > len(ids) {
			end = len(ids)
		}
		chunks = append(chunks, ids[start:end])
	}
	return chunks
}

func uniqueUUIDSlice(ids []uuid.UUID) []uuid.UUID {
	seen := make(map[uuid.UUID]bool, len(ids))
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if id != uuid.Nil && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func fetchMemoriesByStatuses(ctx context.Context, svc *memory.MemoryService, ids []uuid.UUID, statuses []string) (map[uuid.UUID]memory.Memory, error) {
	unique := uniqueUUIDSlice(ids)
	byID := make(map[uuid.UUID]memory.Memory, len(unique))
	for _, chunk := range chunkUUIDs(unique, 100) {
		rows, err := svc.GetBatchByStatuses(ctx, nil, chunk, statuses)
		if err != nil {
			return nil, err
		}
		for _, m := range rows {
			byID[m.ID] = m
		}
	}
	return byID, nil
}

func hydrateDetails(
	ctx context.Context,
	memories []memory.Memory,
	eventSvc *event.EventService,
	ruleSvc *rule.RuleService,
	entitySvc *entity.EntityService,
	knowledgeSvc *knowledge.KnowledgeService,
) (map[uuid.UUID]hydratedDetail, error) {
	var evIDs, ruIDs, enIDs, knIDs []uuid.UUID
	for _, m := range memories {
		switch m.Kind {
		case "event":
			evIDs = append(evIDs, m.ID)
		case "rule":
			ruIDs = append(ruIDs, m.ID)
		case "entity":
			enIDs = append(enIDs, m.ID)
		case "knowledge":
			knIDs = append(knIDs, m.ID)
		}
	}

	out := make(map[uuid.UUID]hydratedDetail, len(memories))

	for _, chunk := range chunkUUIDs(uniqueUUIDSlice(evIDs), 100) {
		rows, err := eventSvc.GetBatch(ctx, nil, chunk)
		if err != nil {
			return nil, err
		}
		for _, item := range rows {
			var parts []string
			parts = append(parts, item.Content)
			if item.TimeText != nil {
				parts = append(parts, *item.TimeText)
			}
			out[item.MemoryID] = hydratedDetail{
				Detail:  event.NewEventResponse(item),
				TextDoc: strings.Join(parts, " "),
			}
		}
	}

	for _, chunk := range chunkUUIDs(uniqueUUIDSlice(ruIDs), 100) {
		rows, err := ruleSvc.GetBatch(ctx, nil, chunk)
		if err != nil {
			return nil, err
		}
		for _, item := range rows {
			var parts []string
			parts = append(parts, item.Content)
			if item.Condition != nil {
				parts = append(parts, *item.Condition)
			}
			out[item.MemoryID] = hydratedDetail{
				Detail:  rule.NewRuleResponse(item),
				TextDoc: strings.Join(parts, " "),
			}
		}
	}

	for _, chunk := range chunkUUIDs(uniqueUUIDSlice(enIDs), 100) {
		rows, err := entitySvc.GetBatch(ctx, nil, chunk)
		if err != nil {
			return nil, err
		}
		for _, item := range rows {
			var parts []string
			if item.EntityType != nil {
				parts = append(parts, *item.EntityType)
			}
			if item.Name != nil {
				parts = append(parts, *item.Name)
			}
			if item.AttrKey != nil {
				parts = append(parts, *item.AttrKey)
			}
			if len(item.AttrValue) > 0 {
				parts = append(parts, string(item.AttrValue))
			}
			out[item.MemoryID] = hydratedDetail{
				Detail:  entity.NewEntityResponse(item),
				TextDoc: strings.Join(parts, " "),
			}
		}
	}

	for _, chunk := range chunkUUIDs(uniqueUUIDSlice(knIDs), 100) {
		rows, err := knowledgeSvc.GetBatch(ctx, nil, chunk)
		if err != nil {
			return nil, err
		}
		for _, item := range rows {
			parts := []string{item.Title, item.Description}
			parts = append(parts, item.Tags...)
			out[item.MemoryID] = hydratedDetail{
				Detail:  knowledge.NewKnowledgeResponse(item),
				TextDoc: strings.Join(parts, " "),
			}
		}
	}

	return out, nil
}

func missingIDsReadError(ids []uuid.UUID, found map[uuid.UUID]memory.Memory, field string) error {
	var issues []dto.ReadIssue
	for i, id := range ids {
		if _, ok := found[id]; ok {
			continue
		}
		idx := i
		issues = append(issues, dto.ReadIssue{
			ObjectType: "memory",
			Index:      &idx,
			Path:       fmt.Sprintf("%s[%d]", field, i),
			Reason:     "记忆不存在或当前不可见",
		})
	}
	det := &dto.ReadError{Stage: "query", Outcome: "not_applied", Issues: issues, Cause: gorm.ErrRecordNotFound}
	return apperr.WithDetails(apperr.New(apperr.CodeMemoryNotFound, "记忆不存在", gorm.ErrRecordNotFound), det)
}
