package service

import (
	"context"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/delete/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
)

type ChannelDeleteService struct {
	db      *gorm.DB
	channel *channel.ChannelService
	link    *link.LinkService
}

func NewChannelDeleteService(db *gorm.DB, channelSvc *channel.ChannelService, linkSvc *link.LinkService) *ChannelDeleteService {
	return &ChannelDeleteService{db: db, channel: channelSvc, link: linkSvc}
}

func (s *ChannelDeleteService) available() error {
	if s == nil || s.db == nil || s.channel == nil || s.link == nil {
		return unavailableDelete("channel", "未配置删除所需的数据库或领域服务")
	}
	return nil
}

// SoftDelete 软删除主题及其直连非 deleted 边，对已 deleted 主题幂等成功，不触碰归属 memory。
func (s *ChannelDeleteService) SoftDelete(ctx context.Context, ids []uuid.UUID) (*dto.DeleteResponse, error) {
	return s.execute(ctx, ids, false)
}

// HardDelete 物理删除主题及其全部直连边，不触碰归属 memory。
func (s *ChannelDeleteService) HardDelete(ctx context.Context, ids []uuid.UUID) (*dto.DeleteResponse, error) {
	return s.execute(ctx, ids, true)
}

func (s *ChannelDeleteService) execute(ctx context.Context, ids []uuid.UUID, hard bool) (*dto.DeleteResponse, error) {
	if err := s.available(); err != nil {
		return nil, err
	}
	if err := validateBatchIDsCount("channel", ids); err != nil {
		return nil, err
	}

	var cascadedLinkIDs []uuid.UUID
	var brokenEvolution []dto.BrokenEvolutionLink
	collectIDs := func() []uuid.UUID {
		all := make([]uuid.UUID, 0, len(ids)+len(cascadedLinkIDs))
		all = append(all, ids...)
		all = append(all, cascadedLinkIDs...)
		return all
	}

	err := runDeleteTx(ctx, s.db, "channel", collectIDs, func(tx *gorm.DB) error {
		locked, err := s.channel.GetBatchForUpdate(ctx, tx, ids)
		if err != nil {
			return err
		}
		found := make(map[uuid.UUID]bool, len(locked))
		for _, ch := range locked {
			found[ch.ID] = true
		}
		if issues := missingIDIssues("channel", ids, found); len(issues) > 0 {
			return notFoundDeleteError("channel", apperr.CodeResourceNotFound, "rolled_back", issues)
		}

		incident, err := s.link.FindIncidentForUpdate(ctx, tx, "channel", ids, hard)
		if err != nil {
			return err
		}
		cascadedLinkIDs, brokenEvolution = extractIncidentLinks(incident)
		for _, chunk := range chunkUUIDs(cascadedLinkIDs, 100) {
			if hard {
				err = s.link.HardDeleteBatch(ctx, tx, chunk)
			} else {
				err = s.link.DeleteBatch(ctx, tx, chunk)
			}
			if err != nil {
				return err
			}
		}
		if hard {
			return s.channel.HardDeleteBatch(ctx, tx, ids)
		}
		return s.channel.DeleteBatch(ctx, tx, ids)
	})
	if err != nil {
		return nil, err
	}
	return &dto.DeleteResponse{
		DeletedIDs:           copyUUIDs(ids),
		CascadedLinkIDs:      cascadedLinkIDs,
		BrokenEvolutionLinks: brokenEvolution,
	}, nil
}
