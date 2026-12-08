package service

import (
	"context"
	"fmt"
	"maps"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/update/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/util"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/entity"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/rule"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/graphstore"
)

type MemoryUpdateService struct {
	embedder     util.Embedder
	graph        graphstore.Writer
	graphTimeout time.Duration
	db           *gorm.DB
	memory       *memory.MemoryService
	event        *event.EventService
	rule         *rule.RuleService
	entity       *entity.EntityService
}

func NewMemoryUpdateService(
	db *gorm.DB,
	memorySvc *memory.MemoryService,
	eventSvc *event.EventService,
	ruleSvc *rule.RuleService,
	entitySvc *entity.EntityService,
	graph graphstore.Writer, graphTimeout time.Duration, embedder util.Embedder,
) *MemoryUpdateService {
	return &MemoryUpdateService{embedder: embedder, graph: graph, graphTimeout: graphTimeout,
		db: db, memory: memorySvc, event: eventSvc, rule: ruleSvc, entity: entitySvc,
	}
}

func (s *MemoryUpdateService) lockAndCheckKind(
	ctx context.Context,
	tx *gorm.DB,
	objectType string,
	ids []uuid.UUID,
) error {
	locked, err := s.memory.GetBatchForUpdate(ctx, tx, ids)
	if err != nil {
		return err
	}
	byID := make(map[uuid.UUID]memory.Memory, len(locked))
	found := make(map[uuid.UUID]bool, len(locked))
	for _, m := range locked {
		byID[m.ID] = m
		found[m.ID] = true
	}
	if issues := missingUpdateIDIssues(objectType, ids, found); len(issues) > 0 {
		return notFoundUpdateError(objectType, apperr.CodeMemoryNotFound, issues)
	}
	var mismatch []dto.UpdateIssue
	for i, id := range ids {
		if byID[id].Kind != objectType {
			idx := i
			mismatch = append(mismatch, dto.UpdateIssue{
				ObjectType: objectType,
				Index:      &idx,
				Path:       fmt.Sprintf("items[%d].id", i),
				Reason:     fmt.Sprintf("目标记忆类型为 %s，与 %s 接口不匹配", byID[id].Kind, objectType),
				Suggestion: "改用与记忆实际类型一致的更新接口",
			})
		}
	}
	if len(mismatch) > 0 {
		det := &dto.UpdateError{Stage: "validate", Outcome: "rolled_back", Issues: mismatch, Cause: gorm.ErrInvalidData}
		return apperr.WithDetails(apperr.New(apperr.CodeMemoryKindMismatch, "记忆类型不匹配", gorm.ErrInvalidData), det)
	}
	return nil
}

func (s *MemoryUpdateService) UpdateEvents(ctx context.Context, plans []dto.EventUpdatePlan) ([]dto.EventUpdateResponse, error) {
	if s == nil || s.graph == nil || s.db == nil || s.memory == nil || s.event == nil {
		return nil, unavailableUpdate("event", "未配置更新所需的数据库或领域服务")
	}
	if len(plans) == 0 || len(plans) > 100 {
		return nil, dto.InvalidArgError("event", nil, "items", "批量更新长度必须在 1 到 100 之间", "", gorm.ErrInvalidData)
	}
	ids := make([]uuid.UUID, len(plans))
	memUpdates := make(map[uuid.UUID]map[string]any)
	detailUpdates := make(map[uuid.UUID]map[string]any)
	for i, p := range plans {
		ids[i] = p.ID
		if len(p.MemoryFields) > 0 {
			memUpdates[p.ID] = maps.Clone(p.MemoryFields)
		}
		if len(p.DetailFields) > 0 {
			detailUpdates[p.ID] = p.DetailFields
		}
	}

	var result []dto.EventUpdateResponse
	err := runUpdateTx(ctx, s.db, "event", func() []uuid.UUID { return ids }, func(tx *gorm.DB) error {
		if err := s.lockAndCheckKind(ctx, tx, "event", ids); err != nil {
			return err
		}
		if len(detailUpdates) > 0 {
			existing, err := s.event.GetBatch(ctx, tx, ids)
			if err != nil {
				return err
			}
			var changedIDs []uuid.UUID
			var texts []string
			for _, item := range existing {
				fields, ok := detailUpdates[item.MemoryID]
				if !ok {
					continue
				}
				text := updatedEventText(item, fields)
				if text != util.EventText(item) {
					changedIDs = append(changedIDs, item.MemoryID)
					texts = append(texts, text)
				}
			}
			if err := setEmbeddingUpdates(ctx, s.embedder, changedIDs, texts, memUpdates); err != nil {
				return err
			}
		}
		if len(memUpdates) > 0 {
			if err := s.memory.UpdateBatch(ctx, tx, memUpdates); err != nil {
				return err
			}
		}
		if len(detailUpdates) > 0 {
			if err := s.event.UpdateBatch(ctx, tx, detailUpdates); err != nil {
				return wrapSubtableUpdateErr(err)
			}
		}
		mRows, err := s.memory.GetBatchForUpdate(ctx, tx, ids)
		if err != nil {
			return err
		}
		dRows, err := s.event.GetBatch(ctx, tx, ids)
		if err != nil {
			return err
		}
		mMap := make(map[uuid.UUID]memory.Memory, len(mRows))
		for _, m := range mRows {
			mMap[m.ID] = m
		}
		dMap := make(map[uuid.UUID]event.Event, len(dRows))
		for _, d := range dRows {
			dMap[d.MemoryID] = d
		}
		result = make([]dto.EventUpdateResponse, len(plans))
		for i, id := range ids {
			d, ok := dMap[id]
			if !ok {
				return wrapSubtableUpdateErr(gorm.ErrRecordNotFound)
			}
			result[i] = dto.EventUpdateResponse{
				Memory: memory.NewMemoryResponse(mMap[id]),
				Event:  event.NewEventResponse(d),
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	{
		graphCtx, graphCancel := context.WithTimeout(ctx, s.graphTimeout)
		graphErr := util.WriteMemoryNodes(graphCtx, s.db, s.graph, ids)
		graphCancel()
		if graphErr != nil {
			return nil, apperr.GraphWriteFailure(graphErr, ids, nil, nil)
		}
	}
	return result, nil
}

func (s *MemoryUpdateService) UpdateRules(ctx context.Context, plans []dto.RuleUpdatePlan) ([]dto.RuleUpdateResponse, error) {
	if s == nil || s.graph == nil || s.db == nil || s.memory == nil || s.rule == nil {
		return nil, unavailableUpdate("rule", "未配置更新所需的数据库或领域服务")
	}
	if len(plans) == 0 || len(plans) > 100 {
		return nil, dto.InvalidArgError("rule", nil, "items", "批量更新长度必须在 1 到 100 之间", "", gorm.ErrInvalidData)
	}
	ids := make([]uuid.UUID, len(plans))
	memUpdates := make(map[uuid.UUID]map[string]any)
	detailUpdates := make(map[uuid.UUID]map[string]any)
	for i, p := range plans {
		ids[i] = p.ID
		if len(p.MemoryFields) > 0 {
			memUpdates[p.ID] = maps.Clone(p.MemoryFields)
		}
		if len(p.DetailFields) > 0 {
			detailUpdates[p.ID] = p.DetailFields
		}
	}

	var result []dto.RuleUpdateResponse
	err := runUpdateTx(ctx, s.db, "rule", func() []uuid.UUID { return ids }, func(tx *gorm.DB) error {
		if err := s.lockAndCheckKind(ctx, tx, "rule", ids); err != nil {
			return err
		}
		if len(detailUpdates) > 0 {
			existing, err := s.rule.GetBatch(ctx, tx, ids)
			if err != nil {
				return err
			}
			var changedIDs []uuid.UUID
			var texts []string
			for _, item := range existing {
				fields, ok := detailUpdates[item.MemoryID]
				if !ok {
					continue
				}
				text := updatedRuleText(item, fields)
				if text != util.RuleText(item) {
					changedIDs = append(changedIDs, item.MemoryID)
					texts = append(texts, text)
				}
			}
			if err := setEmbeddingUpdates(ctx, s.embedder, changedIDs, texts, memUpdates); err != nil {
				return err
			}
		}
		if len(memUpdates) > 0 {
			if err := s.memory.UpdateBatch(ctx, tx, memUpdates); err != nil {
				return err
			}
		}
		if len(detailUpdates) > 0 {
			if err := s.rule.UpdateBatch(ctx, tx, detailUpdates); err != nil {
				return wrapSubtableUpdateErr(err)
			}
		}
		mRows, err := s.memory.GetBatchForUpdate(ctx, tx, ids)
		if err != nil {
			return err
		}
		dRows, err := s.rule.GetBatch(ctx, tx, ids)
		if err != nil {
			return err
		}
		mMap := make(map[uuid.UUID]memory.Memory, len(mRows))
		for _, m := range mRows {
			mMap[m.ID] = m
		}
		dMap := make(map[uuid.UUID]rule.Rule, len(dRows))
		for _, d := range dRows {
			dMap[d.MemoryID] = d
		}
		result = make([]dto.RuleUpdateResponse, len(plans))
		for i, id := range ids {
			d, ok := dMap[id]
			if !ok {
				return wrapSubtableUpdateErr(gorm.ErrRecordNotFound)
			}
			result[i] = dto.RuleUpdateResponse{
				Memory: memory.NewMemoryResponse(mMap[id]),
				Rule:   rule.NewRuleResponse(d),
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	{
		graphCtx, graphCancel := context.WithTimeout(ctx, s.graphTimeout)
		graphErr := util.WriteMemoryNodes(graphCtx, s.db, s.graph, ids)
		graphCancel()
		if graphErr != nil {
			return nil, apperr.GraphWriteFailure(graphErr, ids, nil, nil)
		}
	}
	return result, nil
}

func (s *MemoryUpdateService) UpdateEntities(ctx context.Context, plans []dto.EntityUpdatePlan) ([]dto.EntityUpdateResponse, error) {
	if s == nil || s.graph == nil || s.db == nil || s.memory == nil || s.entity == nil {
		return nil, unavailableUpdate("entity", "未配置更新所需的数据库或领域服务")
	}
	if len(plans) == 0 || len(plans) > 100 {
		return nil, dto.InvalidArgError("entity", nil, "items", "批量更新长度必须在 1 到 100 之间", "", gorm.ErrInvalidData)
	}
	ids := make([]uuid.UUID, len(plans))
	memUpdates := make(map[uuid.UUID]map[string]any)
	detailUpdates := make(map[uuid.UUID]map[string]any)
	for i, p := range plans {
		ids[i] = p.ID
		if len(p.MemoryFields) > 0 {
			memUpdates[p.ID] = maps.Clone(p.MemoryFields)
		}
		if len(p.DetailFields) > 0 {
			detailUpdates[p.ID] = p.DetailFields
		}
	}

	var result []dto.EntityUpdateResponse
	err := runUpdateTx(ctx, s.db, "entity", func() []uuid.UUID { return ids }, func(tx *gorm.DB) error {
		if err := s.lockAndCheckKind(ctx, tx, "entity", ids); err != nil {
			return err
		}
		existingDetails, err := s.entity.GetBatch(ctx, tx, ids)
		if err != nil {
			return err
		}
		dMap := make(map[uuid.UUID]entity.Entity, len(existingDetails))
		for _, d := range existingDetails {
			dMap[d.MemoryID] = d
		}
		var nodeIssues []dto.UpdateIssue
		for i, p := range plans {
			d, ok := dMap[p.ID]
			if !ok {
				return wrapSubtableUpdateErr(gorm.ErrRecordNotFound)
			}
			var idxPtr *int
			if len(plans) > 1 {
				idx := i
				idxPtr = &idx
			}
			if issue := p.ValidateAgainstNodeType(d.NodeType, idxPtr); issue != nil {
				nodeIssues = append(nodeIssues, *issue)
			}
		}
		if len(nodeIssues) > 0 {
			det := &dto.UpdateError{Stage: "validate", Outcome: "rolled_back", Issues: nodeIssues, Cause: gorm.ErrInvalidData}
			return apperr.WithDetails(apperr.New(apperr.CodeInvalidArgument, "参数错误", gorm.ErrInvalidData), det)
		}

		var changedIDs []uuid.UUID
		var texts []string
		for _, item := range existingDetails {
			fields, ok := detailUpdates[item.MemoryID]
			if !ok {
				continue
			}
			text := updatedEntityText(item, fields)
			if text != util.EntityText(item) {
				changedIDs = append(changedIDs, item.MemoryID)
				texts = append(texts, text)
			}
		}
		if err := setEmbeddingUpdates(ctx, s.embedder, changedIDs, texts, memUpdates); err != nil {
			return err
		}

		if len(memUpdates) > 0 {
			if err := s.memory.UpdateBatch(ctx, tx, memUpdates); err != nil {
				return err
			}
		}
		if len(detailUpdates) > 0 {
			if err := s.entity.UpdateBatch(ctx, tx, detailUpdates); err != nil {
				return wrapSubtableUpdateErr(err)
			}
		}
		mRows, err := s.memory.GetBatchForUpdate(ctx, tx, ids)
		if err != nil {
			return err
		}
		dRows, err := s.entity.GetBatch(ctx, tx, ids)
		if err != nil {
			return err
		}
		mMap := make(map[uuid.UUID]memory.Memory, len(mRows))
		for _, m := range mRows {
			mMap[m.ID] = m
		}
		dMapUpdated := make(map[uuid.UUID]entity.Entity, len(dRows))
		for _, d := range dRows {
			dMapUpdated[d.MemoryID] = d
		}
		result = make([]dto.EntityUpdateResponse, len(plans))
		for i, id := range ids {
			result[i] = dto.EntityUpdateResponse{
				Memory: memory.NewMemoryResponse(mMap[id]),
				Entity: entity.NewEntityResponse(dMapUpdated[id]),
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	{
		graphCtx, graphCancel := context.WithTimeout(ctx, s.graphTimeout)
		graphErr := util.WriteMemoryNodes(graphCtx, s.db, s.graph, ids)
		graphCancel()
		if graphErr != nil {
			return nil, apperr.GraphWriteFailure(graphErr, ids, nil, nil)
		}
	}
	return result, nil
}

// RunDomainMemoryWrite 在原单表写入周围核对落库结果，不改变事务或文档语义。
func (s *MemoryUpdateService) RunDomainMemoryWrite(ctx context.Context, ids func() []uuid.UUID, write func() error) error {
	if s == nil || s.graph == nil {
		return gorm.ErrInvalidDB
	}
	return util.RunDomainWrite(ctx, s.db, s.graphTimeout, "memory", ids, write, func(graphCtx context.Context, targets []uuid.UUID) error {
		return util.WriteMemoryNodes(graphCtx, s.db, s.graph, targets)
	}, false)
}

// RunDomainEventWrite 在原单表写入周围核对落库结果，不改变事务或文档语义。
func (s *MemoryUpdateService) RunDomainEventWrite(ctx context.Context, ids func() []uuid.UUID, write func() error) error {
	if s == nil || s.graph == nil {
		return gorm.ErrInvalidDB
	}
	return util.RunDomainWrite(ctx, s.db, s.graphTimeout, "event", ids, write, func(graphCtx context.Context, targets []uuid.UUID) error {
		return util.WriteMemoryNodes(graphCtx, s.db, s.graph, targets)
	}, false)
}

// RunDomainRuleWrite 在原单表写入周围核对落库结果，不改变事务或文档语义。
func (s *MemoryUpdateService) RunDomainRuleWrite(ctx context.Context, ids func() []uuid.UUID, write func() error) error {
	if s == nil || s.graph == nil {
		return gorm.ErrInvalidDB
	}
	return util.RunDomainWrite(ctx, s.db, s.graphTimeout, "rule", ids, write, func(graphCtx context.Context, targets []uuid.UUID) error {
		return util.WriteMemoryNodes(graphCtx, s.db, s.graph, targets)
	}, false)
}

// RunDomainEntityWrite 在原单表写入周围核对落库结果，不改变事务或文档语义。
func (s *MemoryUpdateService) RunDomainEntityWrite(ctx context.Context, ids func() []uuid.UUID, write func() error) error {
	if s == nil || s.graph == nil {
		return gorm.ErrInvalidDB
	}
	return util.RunDomainWrite(ctx, s.db, s.graphTimeout, "entity", ids, write, func(graphCtx context.Context, targets []uuid.UUID) error {
		return util.WriteMemoryNodes(graphCtx, s.db, s.graph, targets)
	}, false)
}
