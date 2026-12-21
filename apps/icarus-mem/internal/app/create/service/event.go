// Package service 编排完整记忆创建，事务边界仅包含 PostgreSQL。
package service

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/utils"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/util"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/graphstore"
)

type EventCreateService struct {
	embedder     util.Embedder
	graph        graphstore.Writer
	graphTimeout time.Duration
	db           *gorm.DB
	memory       *memory.MemoryService
	event        *event.EventService
}

func NewEventCreateService(db *gorm.DB, memoryService *memory.MemoryService, eventService *event.EventService,
	graph graphstore.Writer, graphTimeout time.Duration, embedder util.Embedder,
) *EventCreateService {
	return &EventCreateService{embedder: embedder, graph: graph, graphTimeout: graphTimeout, db: db, memory: memoryService, event: eventService}
}

func (s *EventCreateService) CreateEvent(ctx context.Context, request dto.EventCreateRequest) (*dto.EventCreateResponse, error) {
	metadata, detail, err := request.Models()
	if err != nil {
		return nil, err
	}
	results, err := s.write(ctx, []memory.Memory{*metadata}, []event.Event{*detail}, false)
	if err != nil {
		return nil, err
	}
	return &results[0], nil
}

// CreateEventBatch 先检查整批输入，再用一个事务按输入顺序逐条双写。
func (s *EventCreateService) CreateEventBatch(ctx context.Context, requests []dto.EventCreateRequest) ([]dto.EventCreateResponse, error) {
	if len(requests) == 0 || len(requests) > 100 {
		return nil, &dto.CreateError{
			Stage: "validate", Outcome: "not_applied", Cause: gorm.ErrInvalidData,
			Issues: []dto.CreateIssue{{ObjectType: "event", Path: "items", Reason: "一次必须提供 1 到 100 条事件", Suggestion: "调整批量条目数后重新提交"}},
		}
	}
	metadata := make([]memory.Memory, 0, len(requests))
	details := make([]event.Event, 0, len(requests))
	issues := make([]dto.CreateIssue, 0)
	for i, request := range requests {
		item, detail, err := request.Models()
		if err != nil {
			var failure *dto.CreateError
			if !errors.As(err, &failure) {
				return nil, err
			}
			issues = append(issues, utils.IndexCreateIssues(failure.Issues, i)...)
			continue
		}
		metadata = append(metadata, *item)
		details = append(details, *detail)
	}
	if len(issues) > 0 {
		return nil, &dto.CreateError{Stage: "validate", Outcome: "not_applied", Issues: issues, Cause: gorm.ErrInvalidData}
	}
	return s.write(ctx, metadata, details, true)
}

func (s *EventCreateService) write(ctx context.Context, metadata []memory.Memory, details []event.Event, batch bool) ([]dto.EventCreateResponse, error) {
	if s == nil || s.graph == nil || s.event == nil {
		return nil, utils.UnavailableCreate("event")
	}
	texts := make([]string, len(details))
	for i, detail := range details {
		texts[i] = util.EventText(detail)
	}
	vectors, err := util.GenerateEmbeddings(ctx, s.embedder, texts)
	if err != nil {
		return nil, utils.WithCreateDetails(&dto.CreateError{Stage: "embedding", Outcome: "not_applied", Cause: err})
	}
	for i := range metadata {
		metadata[i].Embedding = &vectors[i]
	}
	err = utils.WriteCreate(ctx, s.db, s.memory, "event", metadata, batch, func(tx *gorm.DB, i int, id uuid.UUID) error {
		details[i].MemoryID = id
		return s.event.Create(ctx, tx, &details[i])
	})
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(metadata))
	for i, m := range metadata {
		ids[i] = m.ID
	}
	{
		graphCtx, graphCancel := context.WithTimeout(ctx, s.graphTimeout)
		graphErr := util.WriteMemoryNodes(graphCtx, s.db, s.graph, ids)
		graphCancel()
		if graphErr != nil {
			return nil, apperr.GraphWriteFailure(graphErr, ids, nil, nil)
		}
	}
	results := make([]dto.EventCreateResponse, len(metadata))
	for i := range metadata {
		results[i] = dto.EventCreateResponse{Memory: memory.NewMemoryResponse(metadata[i]), Event: event.NewEventResponse(details[i])}
	}
	return results, nil
}

// RunDomainWrite 在原单表写入周围核对落库结果，不改变事务或文档语义。
func (s *EventCreateService) RunDomainWrite(ctx context.Context, ids func() []uuid.UUID, write func() error) error {
	if s == nil || s.graph == nil {
		return gorm.ErrInvalidDB
	}
	return util.RunDomainWrite(ctx, s.db, s.graphTimeout, "event", ids, write, func(graphCtx context.Context, targets []uuid.UUID) error {
		return util.WriteMemoryNodes(graphCtx, s.db, s.graph, targets)
	}, false)
}
