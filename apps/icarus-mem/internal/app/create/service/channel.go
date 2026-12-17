package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/utils"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/util"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/graphstore"
)

type ChannelCreateService struct {
	graph        graphstore.Writer
	graphTimeout time.Duration
	db           *gorm.DB
	channel      *channel.ChannelService
}

func NewChannelCreateService(db *gorm.DB, channelService *channel.ChannelService,
	graph graphstore.Writer, graphTimeout time.Duration,
) *ChannelCreateService {
	return &ChannelCreateService{graph: graph, graphTimeout: graphTimeout, db: db, channel: channelService}
}

func (s *ChannelCreateService) CreateChannel(ctx context.Context, request dto.ChannelCreateRequest) (*dto.ChannelCreateResponse, error) {
	item, err := request.Model()
	if err != nil {
		return nil, utils.WithCreateDetails(err)
	}
	results, err := s.write(ctx, []channel.Channel{*item}, false)
	if err != nil {
		return nil, err
	}
	return &results[0], nil
}

// CreateChannelBatch 全量校验并检查批内及活跃库内重名，任一冲突整批拒绝。
func (s *ChannelCreateService) CreateChannelBatch(ctx context.Context, requests []dto.ChannelCreateRequest) ([]dto.ChannelCreateResponse, error) {
	if len(requests) == 0 || len(requests) > 100 {
		return nil, utils.WithCreateDetails(&dto.CreateError{
			Stage: "validate", Outcome: "not_applied", Cause: gorm.ErrInvalidData,
			Issues: []dto.CreateIssue{{ObjectType: "channel", Path: "items", Reason: "一次必须提供 1 到 100 条主题记录", Suggestion: "调整批量条目数后重新提交"}},
		})
	}
	items := make([]channel.Channel, 0, len(requests))
	issues := make([]dto.CreateIssue, 0)
	for i, request := range requests {
		item, err := request.Model()
		if err != nil {
			var failure *dto.CreateError
			if !errors.As(err, &failure) {
				return nil, err
			}
			issues = append(issues, utils.IndexCreateIssues(failure.Issues, i)...)
			continue
		}
		items = append(items, *item)
	}
	if len(issues) > 0 {
		return nil, utils.WithCreateDetails(&dto.CreateError{Stage: "validate", Outcome: "not_applied", Issues: issues, Cause: gorm.ErrInvalidData})
	}

	seen := make(map[string]int, len(items))
	conflictIssues := make([]dto.CreateIssue, 0)
	for i, item := range items {
		if firstIdx, exists := seen[item.Name]; exists {
			conflictIssues = append(conflictIssues, dto.CreateIssue{
				ObjectType: "channel",
				Index:      &[]int{i}[0],
				Path:       fmt.Sprintf("items[%d].name", i),
				Reason:     fmt.Sprintf("与 items[%d] 主题名称重复", firstIdx),
				Suggestion: "同一批次内不允许创建同名主题",
			})
			continue
		}
		seen[item.Name] = i
	}
	if len(conflictIssues) > 0 {
		return nil, channelConflictError(conflictIssues)
	}
	return s.write(ctx, items, true)
}

func (s *ChannelCreateService) write(ctx context.Context, items []channel.Channel, batch bool) ([]dto.ChannelCreateResponse, error) {
	if s == nil || s.graph == nil || s.db == nil || s.channel == nil {
		return nil, utils.WithCreateDetails(utils.UnavailableCreate("channel"))
	}
	names := make([]string, len(items))
	for i := range items {
		names[i] = items[i].Name
	}

	err := utils.WriteStandalone(ctx, s.db, "channel", batch, func(tx *gorm.DB) error {
		existing, err := s.channel.FindActiveByNames(ctx, tx, names)
		if err != nil {
			return err
		}
		if len(existing) > 0 {
			existingSet := make(map[string]bool, len(existing))
			for _, ch := range existing {
				existingSet[ch.Name] = true
			}
			issues := make([]dto.CreateIssue, 0, len(existing))
			for i := range items {
				if !existingSet[items[i].Name] {
					continue
				}
				issue := dto.CreateIssue{
					ObjectType: "channel",
					Path:       "name",
					Reason:     "已存在同名活跃主题",
					Suggestion: "更换主题名称或复用已有活跃主题",
				}
				if batch {
					idx := i
					issue.Index = &idx
					issue.Path = fmt.Sprintf("items[%d].name", i)
				}
				issues = append(issues, issue)
			}
			return channelConflictError(issues)
		}

		if !batch {
			return s.channel.Create(ctx, tx, &items[0])
		}
		return s.channel.CreateBatch(ctx, tx, items)
	})
	if err != nil {
		return nil, utils.WithCreateDetails(err)
	}

	ids := make([]uuid.UUID, len(items))
	for i, item := range items {
		ids[i] = item.ID
	}
	{
		graphCtx, graphCancel := context.WithTimeout(ctx, s.graphTimeout)
		graphErr := util.WriteChannelNodes(graphCtx, s.db, s.graph, ids)
		graphCancel()
		if graphErr != nil {
			return nil, apperr.GraphWriteFailure(graphErr, nil, ids, nil)
		}
	}
	results := make([]dto.ChannelCreateResponse, len(items))
	for i := range items {
		results[i] = dto.ChannelCreateResponse{Channel: channel.NewChannelResponse(items[i])}
	}
	return results, nil
}

func channelConflictError(issues []dto.CreateIssue) error {
	return apperr.WithDetails(
		apperr.New(apperr.CodeResourceConflict, "主题名称已存在", gorm.ErrDuplicatedKey),
		&dto.CreateError{
			Stage:   "validate",
			Outcome: "not_applied",
			Issues:  issues,
			Cause:   gorm.ErrDuplicatedKey,
		},
	)
}

// RunDomainWrite 在原单表写入周围核对落库结果，不改变事务或文档语义。
func (s *ChannelCreateService) RunDomainWrite(ctx context.Context, ids func() []uuid.UUID, write func() error) error {
	if s == nil || s.graph == nil {
		return gorm.ErrInvalidDB
	}
	return util.RunDomainWrite(ctx, s.db, s.graphTimeout, "channel", ids, write, func(graphCtx context.Context, targets []uuid.UUID) error {
		return util.WriteChannelNodes(graphCtx, s.db, s.graph, targets)
	}, false)
}
