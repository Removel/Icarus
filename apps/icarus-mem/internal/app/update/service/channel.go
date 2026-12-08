package service

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/update/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/util"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/graphstore"
)

type ChannelUpdateService struct {
	graph        graphstore.Writer
	graphTimeout time.Duration
	db           *gorm.DB
	channel      *channel.ChannelService
}

func NewChannelUpdateService(db *gorm.DB, channelSvc *channel.ChannelService,
	graph graphstore.Writer, graphTimeout time.Duration,
) *ChannelUpdateService {
	return &ChannelUpdateService{graph: graph, graphTimeout: graphTimeout, db: db, channel: channelSvc}
}

func (s *ChannelUpdateService) Update(ctx context.Context, plans []dto.ChannelUpdatePlan) ([]dto.ChannelUpdateResponse, error) {
	if s == nil || s.graph == nil || s.db == nil || s.channel == nil {
		return nil, unavailableUpdate("channel", "未配置更新所需的数据库或领域服务")
	}
	if len(plans) == 0 || len(plans) > 100 {
		return nil, dto.InvalidArgError("channel", nil, "items", "批量更新长度必须在 1 到 100 之间", "", gorm.ErrInvalidData)
	}
	ids := make([]uuid.UUID, len(plans))
	for i, p := range plans {
		ids[i] = p.ID
	}

	var result []dto.ChannelUpdateResponse
	err := runUpdateTx(ctx, s.db, "channel", func() []uuid.UUID { return ids }, func(tx *gorm.DB) error {
		locked, err := s.channel.GetBatchForUpdate(ctx, tx, ids)
		if err != nil {
			return err
		}
		byID := make(map[uuid.UUID]channel.Channel, len(locked))
		found := make(map[uuid.UUID]bool, len(locked))
		for _, ch := range locked {
			byID[ch.ID] = ch
			found[ch.ID] = true
		}
		if issues := missingUpdateIDIssues("channel", ids, found); len(issues) > 0 {
			return notFoundUpdateError("channel", apperr.CodeResourceNotFound, issues)
		}

		finalActiveNames := make(map[string]int)
		checkNames := make([]string, 0)
		checkNameSet := make(map[string]bool)
		batchFinalState := make(map[uuid.UUID]channel.Channel, len(plans))
		var conflictIssues []dto.UpdateIssue

		for i, p := range plans {
			cur := byID[p.ID]
			finalName := cur.Name
			if p.Name != nil {
				finalName = *p.Name
			}
			finalStatus := cur.Status
			if p.Status != nil {
				finalStatus = *p.Status
			}
			batchFinalState[p.ID] = channel.Channel{ID: p.ID, Name: finalName, Status: finalStatus}

			if finalStatus != "active" {
				continue
			}
			if firstIdx, dup := finalActiveNames[finalName]; dup {
				idx := i
				path := "name"
				if len(plans) > 1 {
					path = fmt.Sprintf("items[%d].name", i)
				}
				conflictIssues = append(conflictIssues, dto.UpdateIssue{
					ObjectType: "channel", Index: &idx, Path: path,
					Reason:     fmt.Sprintf("与 items[%d] 的活跃主题名称冲突", firstIdx),
					Suggestion: "确保同批次内处于 active 状态的主题名称互不重复",
				})
				continue
			}
			finalActiveNames[finalName] = i
			if finalName != cur.Name || cur.Status != "active" {
				if !checkNameSet[finalName] {
					checkNameSet[finalName] = true
					checkNames = append(checkNames, finalName)
				}
			}
		}
		if len(conflictIssues) > 0 {
			det := &dto.UpdateError{Stage: "validate", Outcome: "rolled_back", Issues: conflictIssues, Cause: gorm.ErrDuplicatedKey}
			return apperr.WithDetails(apperr.New(apperr.CodeResourceConflict, "主题名称已存在", gorm.ErrDuplicatedKey), det)
		}

		if len(checkNames) > 0 {
			existingActive, err := s.channel.FindActiveByNames(ctx, tx, checkNames)
			if err != nil {
				return err
			}
			activeOwnerByName := make(map[string]uuid.UUID, len(existingActive))
			for _, ch := range existingActive {
				// 若本批正在把该记录改成非 active 或其他名称，则其原活跃名已释放。
				if next, inBatch := batchFinalState[ch.ID]; inBatch && (next.Status != "active" || next.Name != ch.Name) {
					continue
				}
				activeOwnerByName[ch.Name] = ch.ID
			}
			var dbConflicts []dto.UpdateIssue
			for i, p := range plans {
				next := batchFinalState[p.ID]
				if next.Status != "active" {
					continue
				}
				if ownerID, exists := activeOwnerByName[next.Name]; exists && ownerID != p.ID {
					idx := i
					path := "name"
					if len(plans) > 1 {
						path = fmt.Sprintf("items[%d].name", i)
					}
					dbConflicts = append(dbConflicts, dto.UpdateIssue{
						ObjectType: "channel", Index: &idx, Path: path,
						Reason: "已存在同名的活跃主题", Suggestion: "更换主题名称后再激活或修改",
					})
				}
			}
			if len(dbConflicts) > 0 {
				det := &dto.UpdateError{Stage: "validate", Outcome: "rolled_back", Issues: dbConflicts, Cause: gorm.ErrDuplicatedKey}
				return apperr.WithDetails(apperr.New(apperr.CodeResourceConflict, "主题名称已存在", gorm.ErrDuplicatedKey), det)
			}
		}

		if err := applyChannelUpdatesSafely(ctx, tx, s.channel, plans, byID, batchFinalState); err != nil {
			return err
		}
		updatedRows, err := s.channel.GetBatchForUpdate(ctx, tx, ids)
		if err != nil {
			return err
		}
		uMap := make(map[uuid.UUID]channel.Channel, len(updatedRows))
		for _, ch := range updatedRows {
			uMap[ch.ID] = ch
		}
		result = make([]dto.ChannelUpdateResponse, len(plans))
		for i, id := range ids {
			result[i] = dto.ChannelUpdateResponse{Channel: channel.NewChannelResponse(uMap[id])}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	{
		graphCtx, graphCancel := context.WithTimeout(ctx, s.graphTimeout)
		graphErr := util.WriteChannelNodes(graphCtx, s.db, s.graph, ids)
		graphCancel()
		if graphErr != nil {
			return nil, apperr.GraphWriteFailure(graphErr, nil, ids, nil)
		}
	}
	return result, nil
}

func applyChannelUpdatesSafely(
	ctx context.Context,
	tx *gorm.DB,
	svc *channel.ChannelService,
	plans []dto.ChannelUpdatePlan,
	byID map[uuid.UUID]channel.Channel,
	batchFinalState map[uuid.UUID]channel.Channel,
) error {
	claimedActiveNames := make(map[string]bool)
	for _, p := range plans {
		if next := batchFinalState[p.ID]; next.Status == "active" {
			claimedActiveNames[next.Name] = true
		}
	}

	phase1 := make(map[uuid.UUID]map[string]any)
	phase2 := make(map[uuid.UUID]map[string]any)
	for _, p := range plans {
		cur := byID[p.ID]
		next := batchFinalState[p.ID]
		if next.Status != "active" {
			phase1[p.ID] = p.Fields
			continue
		}
		// 当前为 active 且改名后旧名被批内其他项占用时，先暂存为 archived 释放唯一槽位，再写入最终 active 名称。
		if cur.Status == "active" && next.Name != cur.Name && claimedActiveNames[cur.Name] {
			phase1[p.ID] = map[string]any{"status": "archived"}
			finalFields := make(map[string]any, len(p.Fields)+1)
			for k, v := range p.Fields {
				finalFields[k] = v
			}
			finalFields["status"] = "active"
			phase2[p.ID] = finalFields
			continue
		}
		phase2[p.ID] = p.Fields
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

// RunDomainWrite 在原单表写入周围核对落库结果，不改变事务或文档语义。
func (s *ChannelUpdateService) RunDomainWrite(ctx context.Context, ids func() []uuid.UUID, write func() error) error {
	if s == nil || s.graph == nil {
		return gorm.ErrInvalidDB
	}
	return util.RunDomainWrite(ctx, s.db, s.graphTimeout, "channel", ids, write, func(graphCtx context.Context, targets []uuid.UUID) error {
		return util.WriteChannelNodes(graphCtx, s.db, s.graph, targets)
	}, false)
}
