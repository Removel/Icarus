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
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/entity"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/graphstore"
)

type EntityCreateService struct {
	embedder     util.Embedder
	graph        graphstore.Writer
	graphTimeout time.Duration
	db           *gorm.DB
	memory       *memory.MemoryService
	entity       *entity.EntityService
}

func NewEntityCreateService(db *gorm.DB, memoryService *memory.MemoryService, entityService *entity.EntityService,
	graph graphstore.Writer, graphTimeout time.Duration, embedder util.Embedder,
) *EntityCreateService {
	return &EntityCreateService{embedder: embedder, graph: graph, graphTimeout: graphTimeout, db: db, memory: memoryService, entity: entityService}
}

func (s *EntityCreateService) CreateEntity(ctx context.Context, request dto.EntityCreateRequest) (*dto.EntityCreateResponse, error) {
	metadata, detail, err := request.Models()
	if err != nil {
		return nil, err
	}
	results, err := s.write(ctx, []memory.Memory{*metadata}, []entity.Entity{*detail}, false)
	if err != nil {
		return nil, err
	}
	return &results[0], nil
}

// CreateEntityBatch 允许同批创建实体和属性；不会猜测属性归属或自动建立 link。
func (s *EntityCreateService) CreateEntityBatch(ctx context.Context, requests []dto.EntityCreateRequest) ([]dto.EntityCreateResponse, error) {
	if len(requests) == 0 || len(requests) > 100 {
		return nil, &dto.CreateError{
			Stage: "validate", Outcome: "not_applied", Cause: gorm.ErrInvalidData,
			Issues: []dto.CreateIssue{{ObjectType: "entity", Path: "items", Reason: "一次必须提供 1 到 100 条实体或属性记录", Suggestion: "调整批量条目数后重新提交"}},
		}
	}
	metadata := make([]memory.Memory, 0, len(requests))
	details := make([]entity.Entity, 0, len(requests))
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

func (s *EntityCreateService) write(ctx context.Context, metadata []memory.Memory, details []entity.Entity, batch bool) ([]dto.EntityCreateResponse, error) {
	if s == nil || s.graph == nil || s.entity == nil {
		return nil, utils.UnavailableCreate("entity")
	}
	texts := make([]string, len(details))
	for i, detail := range details {
		texts[i] = util.EntityText(detail)
	}
	vectors, err := util.GenerateEmbeddings(ctx, s.embedder, texts)
	if err != nil {
		return nil, utils.WithCreateDetails(&dto.CreateError{Stage: "embedding", Outcome: "not_applied", Cause: err})
	}
	for i := range metadata {
		metadata[i].Embedding = &vectors[i]
	}
	err = utils.WriteCreate(ctx, s.db, s.memory, "entity", metadata, batch, func(tx *gorm.DB, i int, id uuid.UUID) error {
		details[i].MemoryID = id
		return s.entity.Create(ctx, tx, &details[i])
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
	results := make([]dto.EntityCreateResponse, len(metadata))
	for i := range metadata {
		results[i] = dto.EntityCreateResponse{Memory: memory.NewMemoryResponse(metadata[i]), Entity: entity.NewEntityResponse(details[i])}
	}
	return results, nil
}

// RunDomainWrite 在原单表写入周围核对落库结果，不改变事务或文档语义。
func (s *EntityCreateService) RunDomainWrite(ctx context.Context, ids func() []uuid.UUID, write func() error) error {
	if s == nil || s.graph == nil {
		return gorm.ErrInvalidDB
	}
	return util.RunDomainWrite(ctx, s.db, s.graphTimeout, "entity", ids, write, func(graphCtx context.Context, targets []uuid.UUID) error {
		return util.WriteMemoryNodes(graphCtx, s.db, s.graph, targets)
	}, false)
}
