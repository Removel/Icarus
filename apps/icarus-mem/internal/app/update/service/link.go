package service

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/update/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/util"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/graphstore"
)

type LinkUpdateService struct {
	graph        graphstore.Writer
	graphTimeout time.Duration
	db           *gorm.DB
	memory       *memory.MemoryService
	channel      *channel.ChannelService
	link         *link.LinkService
}

func NewLinkUpdateService(
	db *gorm.DB,
	memorySvc *memory.MemoryService,
	channelSvc *channel.ChannelService,
	linkSvc *link.LinkService,
	graph graphstore.Writer, graphTimeout time.Duration,
) *LinkUpdateService {
	return &LinkUpdateService{graph: graph, graphTimeout: graphTimeout, db: db, memory: memorySvc, channel: channelSvc, link: linkSvc}
}

func (s *LinkUpdateService) Update(ctx context.Context, plans []dto.LinkUpdatePlan) ([]dto.LinkUpdateResponse, error) {
	if s == nil || s.graph == nil || s.db == nil || s.memory == nil || s.channel == nil || s.link == nil {
		return nil, unavailableUpdate("link", "未配置更新所需的数据库或领域服务")
	}
	if len(plans) == 0 || len(plans) > 100 {
		return nil, dto.InvalidArgError("link", nil, "items", "批量更新长度必须在 1 到 100 之间", "", gorm.ErrInvalidData)
	}
	ids := make([]uuid.UUID, len(plans))
	activating := make(map[uuid.UUID]bool)
	for i, p := range plans {
		ids[i] = p.ID
		if p.Status != nil && *p.Status == "active" {
			activating[p.ID] = true
		}
	}

	// 无锁预读目标 link 以确定需按 memory -> channel -> link 锁序校验的端点集合（端点不可变）。
	preRows, err := s.link.GetBatchForUpdate(ctx, nil, ids)
	if err != nil {
		return nil, err
	}
	memSet := make(map[uuid.UUID]bool)
	chSet := make(map[uuid.UUID]bool)
	for _, item := range preRows {
		if !activating[item.ID] {
			continue
		}
		if item.FromKind == "memory" {
			memSet[item.FromRef] = true
		} else if item.FromKind == "channel" {
			chSet[item.FromRef] = true
		}
		if item.ToKind == "memory" {
			memSet[item.ToRef] = true
		} else if item.ToKind == "channel" {
			chSet[item.ToRef] = true
		}
	}
	memIDs := sortedSetKeys(memSet)
	chIDs := sortedSetKeys(chSet)

	var result []dto.LinkUpdateResponse
	err = runUpdateTx(ctx, s.db, "link", func() []uuid.UUID { return ids }, func(tx *gorm.DB) error {
		// 严格遵守全局锁序：先在锁 link 前完成全部 memory -> channel 活跃与存在性加锁检查。
		activeMem := make(map[uuid.UUID]bool, len(memIDs))
		for _, chunk := range chunkUUIDs(memIDs, 100) {
			found, err := s.memory.GetBatchActiveForShare(ctx, tx, chunk)
			if err != nil {
				return err
			}
			for _, m := range found {
				activeMem[m.ID] = true
			}
		}
		var nonActiveMem []uuid.UUID
		for _, id := range memIDs {
			if !activeMem[id] {
				nonActiveMem = append(nonActiveMem, id)
			}
		}
		memExists := make(map[uuid.UUID]bool, len(nonActiveMem))
		for _, chunk := range chunkUUIDs(nonActiveMem, 100) {
			rows, err := s.memory.GetBatchForUpdate(ctx, tx, chunk)
			if err != nil {
				return err
			}
			for _, m := range rows {
				memExists[m.ID] = true
			}
		}

		activeCh := make(map[uuid.UUID]bool, len(chIDs))
		for _, chunk := range chunkUUIDs(chIDs, 100) {
			found, err := s.channel.GetBatchActiveForShare(ctx, tx, chunk)
			if err != nil {
				return err
			}
			for _, ch := range found {
				activeCh[ch.ID] = true
			}
		}
		var nonActiveCh []uuid.UUID
		for _, id := range chIDs {
			if !activeCh[id] {
				nonActiveCh = append(nonActiveCh, id)
			}
		}
		chExists := make(map[uuid.UUID]bool, len(nonActiveCh))
		for _, chunk := range chunkUUIDs(nonActiveCh, 100) {
			rows, err := s.channel.GetBatchForUpdate(ctx, tx, chunk)
			if err != nil {
				return err
			}
			for _, ch := range rows {
				chExists[ch.ID] = true
			}
		}

		locked, err := s.link.GetBatchForUpdate(ctx, tx, ids)
		if err != nil {
			return err
		}
		byID := make(map[uuid.UUID]link.Link, len(locked))
		found := make(map[uuid.UUID]bool, len(locked))
		for _, item := range locked {
			byID[item.ID] = item
			found[item.ID] = true
		}
		if issues := missingUpdateIDIssues("link", ids, found); len(issues) > 0 {
			return notFoundUpdateError("link", apperr.CodeResourceNotFound, issues)
		}

		// 检查待激活边的端点活跃性与是否存在同五元组冲突（排除自身）。
		batchFinalStatus, err := s.validateRestoredLinks(ctx, tx, plans, byID, activeMem, activeCh, memExists, chExists)
		if err != nil {
			return err
		}

		if err := applyLinkUpdatesSafely(ctx, tx, s.link, plans, batchFinalStatus); err != nil {
			return err
		}
		updatedRows, err := s.link.GetBatchForUpdate(ctx, tx, ids)
		if err != nil {
			return err
		}
		uMap := make(map[uuid.UUID]link.Link, len(updatedRows))
		for _, item := range updatedRows {
			uMap[item.ID] = item
		}
		result = make([]dto.LinkUpdateResponse, len(plans))
		for i, id := range ids {
			result[i] = dto.LinkUpdateResponse{Link: link.NewLinkResponse(uMap[id])}
		}
		return nil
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
	return result, nil
}

func applyLinkUpdatesSafely(
	ctx context.Context,
	tx *gorm.DB,
	svc *link.LinkService,
	plans []dto.LinkUpdatePlan,
	batchFinalStatus map[uuid.UUID]string,
) error {
	phase1 := make(map[uuid.UUID]map[string]any)
	phase2 := make(map[uuid.UUID]map[string]any)
	for _, p := range plans {
		if batchFinalStatus[p.ID] != "active" {
			phase1[p.ID] = p.Fields
		} else {
			phase2[p.ID] = p.Fields
		}
	}
	if len(phase1) > 0 {
		if err := svc.UpdateBatch(ctx, tx, phase1); err != nil {
			return err
		}
	}
	if len(phase2) > 0 {
		if err := svc.UpdateBatch(ctx, tx, phase2); err != nil {
			return err
		}
	}
	return nil
}

func (s *LinkUpdateService) validateRestoredLinks(
	ctx context.Context,
	tx *gorm.DB,
	plans []dto.LinkUpdatePlan,
	byID map[uuid.UUID]link.Link,
	activeMem, activeCh, memExists, chExists map[uuid.UUID]bool,
) (map[uuid.UUID]string, error) {
	var missingMem, missingCh []uuid.UUID
	batchFinalStatus := make(map[uuid.UUID]string, len(plans))
	for _, p := range plans {
		cur := byID[p.ID]
		st := cur.Status
		if p.Status != nil {
			st = *p.Status
		}
		batchFinalStatus[p.ID] = st
	}

	var checkDupKeys []link.LinkKey
	keySet := make(map[link.LinkKey]bool)
	batchActiveKeys := make(map[link.LinkKey]int)
	var batchDupIssues []dto.UpdateIssue

	for i, p := range plans {
		cur := byID[p.ID]
		if batchFinalStatus[p.ID] != "active" {
			continue
		}
		// 端点活跃检查（仅当待转为 active 时）
		if p.Status != nil && *p.Status == "active" {
			checkEP := func(kind string, ref uuid.UUID) {
				if kind == "memory" && !activeMem[ref] {
					missingMem = append(missingMem, ref)
				} else if kind == "channel" && !activeCh[ref] {
					missingCh = append(missingCh, ref)
				}
			}
			checkEP(cur.FromKind, cur.FromRef)
			checkEP(cur.ToKind, cur.ToRef)
		}

		k := linkKeyOf(cur)
		if firstIdx, dup := batchActiveKeys[k]; dup {
			idx := i
			path := ""
			if len(plans) > 1 {
				path = fmt.Sprintf("items[%d]", i)
			}
			batchDupIssues = append(batchDupIssues, dto.UpdateIssue{
				ObjectType: "link", Index: &idx, Path: path,
				Reason: fmt.Sprintf("与 items[%d] 构成重复活跃关系", firstIdx),
			})
			continue
		}
		batchActiveKeys[k] = i
		if cur.Status != "active" && !keySet[k] {
			keySet[k] = true
			checkDupKeys = append(checkDupKeys, k)
		}
	}

	if len(missingMem) > 0 || len(missingCh) > 0 {
		var hasMissingMem, hasMissingCh, hasInactiveMem, hasInactiveCh bool
		var issues []dto.UpdateIssue
		for i, p := range plans {
			if p.Status == nil || *p.Status != "active" {
				continue
			}
			cur := byID[p.ID]
			addEP := func(field, kind string, ref uuid.UUID) {
				if kind == "memory" {
					if activeMem[ref] {
						return
					}
					if memExists[ref] {
						hasInactiveMem = true
					} else {
						hasMissingMem = true
					}
				} else {
					if activeCh[ref] {
						return
					}
					if chExists[ref] {
						hasInactiveCh = true
					} else {
						hasMissingCh = true
					}
				}
				idx := i
				path := field
				if len(plans) > 1 {
					path = fmt.Sprintf("items[%d].%s", i, field)
				}
				issues = append(issues, dto.UpdateIssue{
					ObjectType: "link", Index: &idx, Path: path,
					Reason: fmt.Sprintf("关联端点 %s 不存在或非活跃状态", kind),
				})
			}
			addEP("from_ref", cur.FromKind, cur.FromRef)
			addEP("to_ref", cur.ToKind, cur.ToRef)
		}
		code := apperr.CodeResourceNotFound
		msg := "关联端点不存在"
		cause := gorm.ErrRecordNotFound
		switch {
		case hasInactiveMem || hasInactiveCh:
			code = apperr.CodeMemoryStateConflict
			msg = "当前端点状态不允许激活关系"
			cause = gorm.ErrInvalidData
		case hasMissingMem && !hasMissingCh:
			code = apperr.CodeMemoryNotFound
			msg = "记忆不存在"
		}
		det := &dto.UpdateError{Stage: "validate", Outcome: "rolled_back", Issues: issues, Cause: cause}
		return nil, apperr.WithDetails(apperr.New(code, msg, cause), det)
	}

	if len(batchDupIssues) > 0 {
		det := &dto.UpdateError{Stage: "validate", Outcome: "rolled_back", Issues: batchDupIssues, Cause: gorm.ErrDuplicatedKey}
		return nil, apperr.WithDetails(apperr.New(apperr.CodeResourceConflict, "关系已存在", gorm.ErrDuplicatedKey), det)
	}

	if len(checkDupKeys) > 0 {
		dups, err := s.link.FindActiveDuplicates(ctx, tx, checkDupKeys)
		if err != nil {
			return nil, err
		}
		activeByKey := make(map[link.LinkKey]uuid.UUID, len(dups))
		for _, d := range dups {
			if st, inBatch := batchFinalStatus[d.ID]; inBatch && st != "active" {
				continue
			}
			activeByKey[linkKeyOf(d)] = d.ID
		}
		var dbDups []dto.UpdateIssue
		for i, p := range plans {
			cur := byID[p.ID]
			if batchFinalStatus[p.ID] != "active" {
				continue
			}
			if ownerID, exists := activeByKey[linkKeyOf(cur)]; exists && ownerID != p.ID {
				idx := i
				path := ""
				if len(plans) > 1 {
					path = fmt.Sprintf("items[%d]", i)
				}
				dbDups = append(dbDups, dto.UpdateIssue{
					ObjectType: "link", Index: &idx, Path: path,
					Reason: "已存在相同的活跃关系", Suggestion: "复用已有活跃关系，勿重复激活",
				})
			}
		}
		if len(dbDups) > 0 {
			det := &dto.UpdateError{Stage: "validate", Outcome: "rolled_back", Issues: dbDups, Cause: gorm.ErrDuplicatedKey}
			return nil, apperr.WithDetails(apperr.New(apperr.CodeResourceConflict, "关系已存在", gorm.ErrDuplicatedKey), det)
		}
	}
	return batchFinalStatus, nil
}

func linkKeyOf(item link.Link) link.LinkKey {
	return link.LinkKey{
		FromKind: item.FromKind,
		FromRef:  item.FromRef,
		ToKind:   item.ToKind,
		ToRef:    item.ToRef,
		Category: item.Category,
	}
}

func sortedSetKeys(m map[uuid.UUID]bool) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(m))
	for id := range m {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out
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

// RunDomainWrite 在原单表写入周围核对落库结果，不改变事务或文档语义。
func (s *LinkUpdateService) RunDomainWrite(ctx context.Context, ids func() []uuid.UUID, write func() error) error {
	if s == nil || s.graph == nil {
		return gorm.ErrInvalidDB
	}
	return util.RunDomainWrite(ctx, s.db, s.graphTimeout, "link", ids, write, func(graphCtx context.Context, targets []uuid.UUID) error {
		return util.WriteLinkEdges(graphCtx, s.db, s.graph, targets)
	}, false)
}
