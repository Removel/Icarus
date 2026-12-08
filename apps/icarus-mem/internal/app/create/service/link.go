package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/utils"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/util"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/graphstore"
)

type LinkCreateService struct {
	graph        graphstore.Writer
	graphTimeout time.Duration
	db           *gorm.DB
	memory       *memory.MemoryService
	channel      *channel.ChannelService
	link         *link.LinkService
}

func NewLinkCreateService(
	db *gorm.DB,
	memoryService *memory.MemoryService,
	channelService *channel.ChannelService,
	linkService *link.LinkService,
	graph graphstore.Writer, graphTimeout time.Duration,
) *LinkCreateService {
	return &LinkCreateService{graph: graph, graphTimeout: graphTimeout, db: db, memory: memoryService, channel: channelService, link: linkService}
}

func (s *LinkCreateService) CreateLink(ctx context.Context, request dto.LinkCreateRequest) (*dto.LinkCreateResponse, error) {
	item, err := request.Model()
	if err != nil {
		return nil, utils.WithCreateDetails(err)
	}
	results, err := s.write(ctx, []link.Link{*item}, false)
	if err != nil {
		return nil, err
	}
	return &results[0], nil
}

// CreateLinkBatch 全量校验并检查批内重边、事务内端点活跃性及数据库重边冲突。
func (s *LinkCreateService) CreateLinkBatch(ctx context.Context, requests []dto.LinkCreateRequest) ([]dto.LinkCreateResponse, error) {
	if len(requests) == 0 || len(requests) > 100 {
		return nil, utils.WithCreateDetails(&dto.CreateError{
			Stage: "validate", Outcome: "not_applied", Cause: gorm.ErrInvalidData,
			Issues: []dto.CreateIssue{{ObjectType: "link", Path: "items", Reason: "一次必须提供 1 到 100 条关系记录", Suggestion: "调整批量条目数后重新提交"}},
		})
	}
	items := make([]link.Link, 0, len(requests))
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

	seen := make(map[link.LinkKey]int, len(items))
	conflictIssues := make([]dto.CreateIssue, 0)
	for i, item := range items {
		key := utils.LinkKeyOf(item)
		if firstIdx, exists := seen[key]; exists {
			idx := i
			conflictIssues = append(conflictIssues, dto.CreateIssue{
				ObjectType: "link",
				Index:      &idx,
				Path:       fmt.Sprintf("items[%d]", i),
				Reason:     fmt.Sprintf("与 items[%d] 构成重复关系", firstIdx),
				Suggestion: "同一批次内不允许重复建立相同方向与类别的关系",
			})
			continue
		}
		seen[key] = i
	}
	if len(conflictIssues) > 0 {
		return nil, utils.LinkConflictError(conflictIssues)
	}
	return s.write(ctx, items, true)
}

func (s *LinkCreateService) write(ctx context.Context, items []link.Link, batch bool) ([]dto.LinkCreateResponse, error) {
	if s == nil || s.graph == nil || s.db == nil || s.memory == nil || s.channel == nil || s.link == nil {
		return nil, utils.WithCreateDetails(utils.UnavailableCreate("link"))
	}

	memIDs, chIDs := collectSortedEndpoints(items)
	keys := make([]link.LinkKey, len(items))
	for i, item := range items {
		keys[i] = utils.LinkKeyOf(item)
	}

	err := utils.WriteStandalone(ctx, s.db, "link", batch, func(tx *gorm.DB) error {
		activeMem := make(map[uuid.UUID]bool, len(memIDs))
		for _, chunk := range utils.ChunkUUIDs(memIDs, 100) {
			found, err := s.memory.GetBatchActiveForShare(ctx, tx, chunk)
			if err != nil {
				return err
			}
			for _, m := range found {
				activeMem[m.ID] = true
			}
		}

		activeCh := make(map[uuid.UUID]bool, len(chIDs))
		for _, chunk := range utils.ChunkUUIDs(chIDs, 100) {
			found, err := s.channel.GetBatchActiveForShare(ctx, tx, chunk)
			if err != nil {
				return err
			}
			for _, ch := range found {
				activeCh[ch.ID] = true
			}
		}

		if err := validateActiveEndpoints(items, activeMem, activeCh, batch); err != nil {
			return err
		}

		dups, err := s.link.FindActiveDuplicates(ctx, tx, keys)
		if err != nil {
			return err
		}
		if len(dups) > 0 {
			dupSet := make(map[link.LinkKey]bool, len(dups))
			for _, d := range dups {
				dupSet[utils.LinkKeyOf(d)] = true
			}
			issues := make([]dto.CreateIssue, 0, len(dups))
			for i, item := range items {
				if !dupSet[utils.LinkKeyOf(item)] {
					continue
				}
				issue := dto.CreateIssue{
					ObjectType: "link",
					Path:       "",
					Reason:     "已存在相同的活跃关系",
					Suggestion: "复用已有活跃关系，或更换关系类别后再创建",
				}
				if batch {
					idx := i
					issue.Index = &idx
					issue.Path = fmt.Sprintf("items[%d]", i)
				}
				issues = append(issues, issue)
			}
			return utils.LinkConflictError(issues)
		}

		if !batch {
			return s.link.Create(ctx, tx, &items[0])
		}
		return s.link.CreateBatch(ctx, tx, items)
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
		graphErr := util.WriteLinkEdges(graphCtx, s.db, s.graph, ids)
		graphCancel()
		if graphErr != nil {
			return nil, apperr.GraphWriteFailure(graphErr, nil, nil, ids)
		}
	}
	results := make([]dto.LinkCreateResponse, len(items))
	for i := range items {
		results[i] = dto.LinkCreateResponse{Link: link.NewLinkResponse(items[i])}
	}
	return results, nil
}

func collectSortedEndpoints(items []link.Link) (memIDs, chIDs []uuid.UUID) {
	memSet := make(map[uuid.UUID]bool)
	chSet := make(map[uuid.UUID]bool)
	add := func(kind string, id uuid.UUID) {
		switch kind {
		case "memory":
			if !memSet[id] {
				memSet[id] = true
				memIDs = append(memIDs, id)
			}
		case "channel":
			if !chSet[id] {
				chSet[id] = true
				chIDs = append(chIDs, id)
			}
		}
	}
	for _, item := range items {
		add(item.FromKind, item.FromRef)
		add(item.ToKind, item.ToRef)
	}
	sort.Slice(memIDs, func(i, j int) bool { return memIDs[i].String() < memIDs[j].String() })
	sort.Slice(chIDs, func(i, j int) bool { return chIDs[i].String() < chIDs[j].String() })
	return memIDs, chIDs
}

func validateActiveEndpoints(items []link.Link, activeMem, activeCh map[uuid.UUID]bool, batch bool) error {
	issues := make([]dto.CreateIssue, 0)
	missingChannel := false
	missingMemory := false

	check := func(i int, field, kind string, id uuid.UUID) {
		var ok bool
		if kind == "memory" {
			ok = activeMem[id]
		} else {
			ok = activeCh[id]
		}
		if ok {
			return
		}
		if kind == "memory" {
			missingMemory = true
		} else {
			missingChannel = true
		}
		issue := dto.CreateIssue{
			ObjectType: "link",
			Path:       field,
			Reason:     fmt.Sprintf("引用的 %s 端点不存在或非活跃状态", kind),
			Suggestion: "确认端点已创建且处于 active 状态后重试",
		}
		if batch {
			idx := i
			issue.Index = &idx
			issue.Path = fmt.Sprintf("items[%d].%s", i, field)
		}
		issues = append(issues, issue)
	}

	for i, item := range items {
		check(i, "from_ref", item.FromKind, item.FromRef)
		check(i, "to_ref", item.ToKind, item.ToRef)
	}
	if len(issues) == 0 {
		return nil
	}

	code := apperr.CodeResourceNotFound
	msg := "关联端点不存在"
	if missingMemory && !missingChannel {
		code = apperr.CodeMemoryNotFound
		msg = "记忆不存在"
	}
	return apperr.WithDetails(
		apperr.New(code, msg, gorm.ErrRecordNotFound),
		&dto.CreateError{
			Stage:   "validate",
			Outcome: "not_applied",
			Issues:  issues,
			Cause:   gorm.ErrRecordNotFound,
		},
	)
}

// RunDomainWrite 在原单表写入周围核对落库结果，不改变事务或文档语义。
func (s *LinkCreateService) RunDomainWrite(ctx context.Context, ids func() []uuid.UUID, write func() error) error {
	if s == nil || s.graph == nil {
		return gorm.ErrInvalidDB
	}
	return util.RunDomainWrite(ctx, s.db, s.graphTimeout, "link", ids, write, func(graphCtx context.Context, targets []uuid.UUID) error {
		return util.WriteLinkEdges(graphCtx, s.db, s.graph, targets)
	}, false)
}
