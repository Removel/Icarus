package service

import (
	"context"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/delete/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/util"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/graphstore"
)

type LinkDeleteService struct {
	graph        graphstore.Writer
	graphTimeout time.Duration
	db           *gorm.DB
	link         *link.LinkService
}

func NewLinkDeleteService(db *gorm.DB, linkSvc *link.LinkService,
	graph graphstore.Writer, graphTimeout time.Duration,
) *LinkDeleteService {
	return &LinkDeleteService{graph: graph, graphTimeout: graphTimeout, db: db, link: linkSvc}
}

func (s *LinkDeleteService) available() error {
	if s == nil || s.graph == nil || s.db == nil || s.link == nil {
		return unavailableDelete("link", "未配置删除所需的数据库或领域服务")
	}
	return nil
}

// SoftDelete 仅软删除指定关系，不修改端点节点。
func (s *LinkDeleteService) SoftDelete(ctx context.Context, ids []uuid.UUID) (*dto.DeleteResponse, error) {
	return s.execute(ctx, ids, false)
}

// HardDelete 仅物理删除指定关系，不修改端点节点。
func (s *LinkDeleteService) HardDelete(ctx context.Context, ids []uuid.UUID) (*dto.DeleteResponse, error) {
	return s.execute(ctx, ids, true)
}

func (s *LinkDeleteService) execute(ctx context.Context, ids []uuid.UUID, hard bool) (*dto.DeleteResponse, error) {
	if err := s.available(); err != nil {
		return nil, err
	}
	if err := validateBatchIDsCount("link", ids); err != nil {
		return nil, err
	}

	collectIDs := func() []uuid.UUID { return copyUUIDs(ids) }
	err := runDeleteTx(ctx, s.db, "link", collectIDs, func(tx *gorm.DB) error {
		locked, err := s.link.GetBatchForUpdate(ctx, tx, ids)
		if err != nil {
			return err
		}
		found := make(map[uuid.UUID]bool, len(locked))
		for _, item := range locked {
			found[item.ID] = true
		}
		if issues := missingIDIssues("link", ids, found); len(issues) > 0 {
			return notFoundDeleteError("link", apperr.CodeResourceNotFound, "rolled_back", issues)
		}
		if hard {
			return s.link.HardDeleteBatch(ctx, tx, ids)
		}
		return s.link.DeleteBatch(ctx, tx, ids)
	})
	if err != nil {
		return nil, err
	}
	{
		graphCtx, graphCancel := context.WithTimeout(ctx, s.graphTimeout)
		graphErr := util.WriteLinkEdges(graphCtx, s.db, s.graph, ids)
		graphCancel()
		if graphErr != nil {
			return nil, apperr.GraphWriteFailure(graphErr, nil, nil, ids)
		}
	}
	return &dto.DeleteResponse{
		DeletedIDs:           copyUUIDs(ids),
		CascadedLinkIDs:      []uuid.UUID{},
		BrokenEvolutionLinks: []dto.BrokenEvolutionLink{},
	}, nil
}

// RunDomainWrite 在原单表写入周围核对落库结果，不改变事务或文档语义。
func (s *LinkDeleteService) RunDomainWrite(ctx context.Context, ids func() []uuid.UUID, write func() error) error {
	if s == nil || s.graph == nil {
		return gorm.ErrInvalidDB
	}
	return util.RunDomainWrite(ctx, s.db, s.graphTimeout, "link", ids, write, func(graphCtx context.Context, targets []uuid.UUID) error {
		return util.WriteLinkEdges(graphCtx, s.db, s.graph, targets)
	}, true)
}
