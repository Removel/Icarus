package service

import (
	"context"
	"fmt"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/util"
	"math"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/update/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/graphstore"
)

type LifecyclePolicy struct {
	PromoteMidUses        int32
	PromoteLongUses       int32
	PromoteLongImportance float32
	MidDecayDays          float32
	LongDecayDays         float32
	ArchiveScoreThreshold float64
	DemoteScoreThreshold  float64
}

func DefaultLifecyclePolicy() LifecyclePolicy {
	return LifecyclePolicy{
		PromoteMidUses:        3,
		PromoteLongUses:       8,
		PromoteLongImportance: 0.6,
		MidDecayDays:          30,
		LongDecayDays:         90,
		ArchiveScoreThreshold: 0.10,
		DemoteScoreThreshold:  0.25,
	}
}

type LifecycleService struct {
	graph        graphstore.Writer
	graphTimeout time.Duration
	db           *gorm.DB
	memory       *memory.MemoryService
	policy       LifecyclePolicy
}

func NewLifecycleService(db *gorm.DB, memorySvc *memory.MemoryService, policy LifecyclePolicy,
	graph graphstore.Writer, graphTimeout time.Duration,
) *LifecycleService {
	return &LifecycleService{graph: graph, graphTimeout: graphTimeout, db: db, memory: memorySvc, policy: policy}
}

// RecordUsage 递增被真正使用到的活跃记忆统计并按 LifecyclePolicy 执行可控晋升（保留有限 decay_days）。
func (s *LifecycleService) RecordUsage(ctx context.Context, ids []uuid.UUID, now time.Time) (*dto.UsageFeedbackResponse, error) {
	if s == nil || s.graph == nil || s.db == nil || s.memory == nil {
		return nil, unavailableUpdate("memory", "未配置更新所需的数据库或领域服务")
	}
	if len(ids) == 0 || len(ids) > 100 {
		return nil, dto.InvalidArgError("memory", nil, "memory_ids", "memory_ids 长度必须在 1 到 100 之间", "", gorm.ErrInvalidData)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}

	var resp dto.UsageFeedbackResponse
	err := runUpdateTx(ctx, s.db, "memory", func() []uuid.UUID { return ids }, func(tx *gorm.DB) error {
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
		if issues := missingUpdateIDIssues("memory", ids, found); len(issues) > 0 {
			for j := range issues {
				issues[j].Path = fmt.Sprintf("memory_ids[%d]", *issues[j].Index)
			}
			return notFoundUpdateError("memory", apperr.CodeMemoryNotFound, issues)
		}

		var stateIssues []dto.UpdateIssue
		for i, id := range ids {
			m := byID[id]
			if m.Status != "active" {
				idx := i
				stateIssues = append(stateIssues, dto.UpdateIssue{
					ObjectType: "memory",
					Index:      &idx,
					Path:       fmt.Sprintf("memory_ids[%d]", i),
					Reason:     fmt.Sprintf("记忆当前状态为 %s，仅允许对 active 记忆记录使用反馈", m.Status),
					Suggestion: "先恢复为 active 或剔除已归档/删除的 ID",
				})
			}
		}
		if len(stateIssues) > 0 {
			det := &dto.UpdateError{Stage: "validate", Outcome: "rolled_back", Issues: stateIssues, Cause: gorm.ErrInvalidData}
			return apperr.WithDetails(apperr.New(apperr.CodeMemoryStateConflict, "当前记忆状态不允许此操作", gorm.ErrInvalidData), det)
		}

		updates := make(map[uuid.UUID]map[string]any, len(ids))
		items := make([]dto.UsageFeedbackItemResponse, len(ids))
		for i, id := range ids {
			m := byID[id]
			newCount := m.UseCount + 1
			newTier := m.Tier
			var newDecay *float32
			if m.DecayDays != nil {
				v := *m.DecayDays
				newDecay = &v
			}

			fields := map[string]any{
				"use_count":    newCount,
				"last_used_at": now,
			}

			if (m.Kind == "event" || m.Kind == "entity") && m.Tier != "long" {
				if newCount >= s.policy.PromoteLongUses && m.Importance >= s.policy.PromoteLongImportance {
					newTier = "long"
					fields["tier"] = newTier
					if m.Kind == "event" && newDecay != nil && *newDecay < s.policy.LongDecayDays {
						v := s.policy.LongDecayDays
						newDecay = &v
						fields["decay_days"] = v
					}
				} else if m.Tier == "short" && newCount >= s.policy.PromoteMidUses {
					newTier = "mid"
					fields["tier"] = newTier
					if m.Kind == "event" && newDecay != nil && *newDecay < s.policy.MidDecayDays {
						v := s.policy.MidDecayDays
						newDecay = &v
						fields["decay_days"] = v
					}
				}
			}
			updates[id] = fields
			items[i] = dto.UsageFeedbackItemResponse{
				MemoryID:     id,
				UseCount:     newCount,
				LastUsedAt:   now,
				PreviousTier: m.Tier,
				Tier:         newTier,
				Promoted:     newTier != m.Tier,
				DecayDays:    newDecay,
			}
		}

		if err := s.memory.UpdateBatch(ctx, tx, updates); err != nil {
			return err
		}
		resp = dto.UsageFeedbackResponse{Items: items}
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
	return &resp, nil
}

// Maintain 按打分公式评估带半衰期的活跃记忆，执行 long -> mid 降级或 active -> archived 归档。
func (s *LifecycleService) Maintain(ctx context.Context, req dto.MaintainRequest, now time.Time) (*dto.MaintainResponse, error) {
	if s == nil || s.graph == nil || s.db == nil || s.memory == nil {
		return nil, unavailableUpdate("memory", "未配置更新所需的数据库或领域服务")
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}

	resp := &dto.MaintainResponse{
		DryRun:   req.DryRun,
		Demoted:  make([]dto.MaintainDemoteItem, 0),
		Archived: make([]dto.MaintainArchiveItem, 0),
	}

	tx := s.db.WithContext(ctx).Begin()
	if tx.Error != nil {
		det := &dto.UpdateError{
			Stage: "begin", Outcome: "not_applied", Cause: tx.Error,
			Issues: []dto.UpdateIssue{{ObjectType: "memory", Reason: "无法开启维护事务"}},
		}
		return nil, apperr.WithDetails(tx.Error, det)
	}
	closed := false
	defer func() {
		if !closed {
			_ = tx.Rollback().Error
		}
	}()

	var candidates []memory.Memory
	if len(req.IDs) > 0 {
		locked, err := s.memory.GetBatchForUpdate(ctx, tx, req.IDs)
		if err != nil {
			_ = tx.Rollback().Error
			closed = true
			return nil, err
		}
		found := make(map[uuid.UUID]bool, len(locked))
		byID := make(map[uuid.UUID]memory.Memory, len(locked))
		for _, m := range locked {
			found[m.ID] = true
			byID[m.ID] = m
		}
		if issues := missingUpdateIDIssues("memory", req.IDs, found); len(issues) > 0 {
			for j := range issues {
				issues[j].Path = fmt.Sprintf("ids[%d]", *issues[j].Index)
			}
			_ = tx.Rollback().Error
			closed = true
			return nil, notFoundUpdateError("memory", apperr.CodeMemoryNotFound, issues)
		}
		for _, id := range req.IDs {
			m := byID[id]
			if m.Status == "active" && m.DecayDays != nil && *m.DecayDays > 0 {
				candidates = append(candidates, m)
			}
		}
	} else {
		var err error
		candidates, err = s.memory.FindDecayCandidatesForUpdate(ctx, tx, nil, req.Limit)
		if err != nil {
			_ = tx.Rollback().Error
			closed = true
			return nil, err
		}
	}

	updates := make(map[uuid.UUID]map[string]any)
	for _, m := range candidates {
		if m.DecayDays == nil || *m.DecayDays <= 0 || m.Status != "active" {
			continue
		}
		resp.Evaluated++
		score := computeLifecycleScore(m, now)
		if score < s.policy.ArchiveScoreThreshold {
			updates[m.ID] = map[string]any{"status": "archived"}
			resp.Archived = append(resp.Archived, dto.MaintainArchiveItem{
				MemoryID: m.ID,
				FromTier: m.Tier,
				Score:    score,
			})
		} else if m.Tier == "long" && score < s.policy.DemoteScoreThreshold {
			fields := map[string]any{"tier": "mid"}
			if m.Kind == "event" && *m.DecayDays > s.policy.MidDecayDays {
				fields["decay_days"] = s.policy.MidDecayDays
			}
			updates[m.ID] = fields
			resp.Demoted = append(resp.Demoted, dto.MaintainDemoteItem{
				MemoryID: m.ID,
				FromTier: "long",
				ToTier:   "mid",
				Score:    score,
			})
		}
	}

	if req.DryRun {
		_ = tx.Rollback().Error
		closed = true
		return resp, nil
	}
	if len(updates) > 0 {
		if err := s.memory.UpdateBatch(ctx, tx, updates); err != nil {
			rbErr := tx.Rollback().Error
			closed = true
			outcome := "rolled_back"
			cause := err
			if rbErr != nil {
				outcome = "unknown"
				cause = fmt.Errorf("%w (rollback: %v)", err, rbErr)
			}
			det := &dto.UpdateError{
				Stage: "maintain_memory", Outcome: outcome, Cause: cause,
				Issues: []dto.UpdateIssue{{ObjectType: "memory", Reason: "生命周期维护写入失败"}},
			}
			return nil, apperr.WithDetails(err, det)
		}
	}
	if err := tx.Commit().Error; err != nil {
		closed = true
		det := &dto.UpdateError{
			Stage: "commit", Outcome: "unknown", Cause: err,
			Issues: []dto.UpdateIssue{{ObjectType: "memory", Reason: "生命周期维护事务提交结果无法确认"}},
		}
		return nil, apperr.WithDetails(err, det)
	}
	closed = true
	changedIDs := make([]uuid.UUID, 0, len(updates))
	for id := range updates {
		changedIDs = append(changedIDs, id)
	}
	if len(changedIDs) > 0 {
		{
			graphCtx, graphCancel := context.WithTimeout(ctx, s.graphTimeout)
			graphErr := util.WriteMemoryNodes(graphCtx, s.db, s.graph, changedIDs)
			graphCancel()
			if graphErr != nil {
				return nil, apperr.GraphWriteFailure(graphErr, changedIDs, nil, nil)
			}
		}
	}
	return resp, nil
}

func computeLifecycleScore(m memory.Memory, now time.Time) float64 {
	pType := 0.50
	switch m.Kind {
	case "entity":
		pType = 0.70
	case "event":
		pType = 0.50
	case "knowledge":
		pType = 0.60
	case "rule":
		pType = 0.85
	}
	base := pType * float64(m.Importance) * float64(m.SourceTrust)
	if base < 0.05 {
		base = 0.05
	} else if base > 1.0 {
		base = 1.0
	}

	refTime := m.CreatedAt
	if m.LastUsedAt != nil {
		refTime = *m.LastUsedAt
	}
	days := now.Sub(refTime).Hours() / 24.0
	if days < 0 {
		days = 0
	}
	decay := math.Pow(0.5, days/float64(*m.DecayDays))

	boost := 1.0 + 0.1*math.Log1p(float64(m.UseCount))
	if boost > 1.5 {
		boost = 1.5
	}
	return base * decay * boost
}
