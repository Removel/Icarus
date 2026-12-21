package util

import (
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
)

// RunDomainWrite 仅核对直接写的 PG 结果；图操作由调用方对象编排执行。
func RunDomainWrite(ctx context.Context, db *gorm.DB, timeout time.Duration, kind string, ids func() []uuid.UUID, write func() error, apply func(context.Context, []uuid.UUID) error, checkDangling bool) error {
	if db == nil || apply == nil {
		return apperr.New(apperr.CodeServiceUnavailable, "未配置写入所需服务", gorm.ErrInvalidDB)
	}
	capture := func(readCtx context.Context, targets []uuid.UUID) (map[uuid.UUID]any, error) {
		states := make(map[uuid.UUID]any, len(targets))
		for _, id := range UniqueIDs(targets) {
			if id == uuid.Nil {
				continue
			}
			state, err := directGraphState(readCtx, db, kind, id)
			if err != nil {
				return nil, err
			}
			states[id] = state
		}
		return states, nil
	}
	before, err := capture(ctx, ids())
	if err != nil {
		return err
	}
	pgErr := write()
	targets := UniqueIDs(ids())
	verifyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	after, verifyErr := capture(verifyCtx, targets)
	cancel()
	memoryIDs, channelIDs, linkIDs := targets, []uuid.UUID(nil), []uuid.UUID(nil)
	if kind == "channel" {
		memoryIDs = nil
		channelIDs = targets
	} else if kind == "link" {
		memoryIDs = nil
		linkIDs = targets
	}
	if verifyErr != nil {
		failure := apperr.GraphWriteFailure(verifyErr, memoryIDs, channelIDs, linkIDs).(*apperr.Error)
		details := failure.Details.(*apperr.WriteResultDetails)
		details.Stage = "verify_pg"
		details.GraphOutcome = "not_applied"
		if pgErr != nil {
			details.Outcome = "unknown"
			details.PGOutcome = "unknown"
			return apperr.WithDetails(pgErr, details)
		}
		return failure
	}
	if pgErr != nil {
		targets = nil
		for id, state := range after {
			if !reflect.DeepEqual(before[id], state) {
				targets = append(targets, id)
			}
		}
		if len(targets) == 0 {
			return pgErr
		}
		memoryIDs, channelIDs, linkIDs = targets, nil, nil
		if kind == "channel" {
			memoryIDs = nil
			channelIDs = targets
		} else if kind == "link" {
			memoryIDs = nil
			linkIDs = targets
		}
	}
	graphCtx, graphCancel := context.WithTimeout(ctx, timeout)
	defer graphCancel()
	graphErr := apply(graphCtx, targets)
	if graphErr != nil {
		graphErr = apperr.GraphWriteFailure(graphErr, memoryIDs, channelIDs, linkIDs)
	}
	// 单表硬删不会清理 PG link；图中移除端点后如实报告这些悬空关系。
	if graphErr == nil && checkDangling && (kind == "memory" || kind == "channel") {
		var missing []uuid.UUID
		for _, id := range targets {
			if after[id] == nil {
				missing = append(missing, id)
			}
		}
		if len(missing) > 0 {
			incident, err := link.NewLinkService(link.NewLinkRepository(db)).FindIncidentForUpdate(ctx, nil, kind, missing, true)
			if err != nil {
				graphErr = apperr.GraphWriteFailure(err, memoryIDs, channelIDs, linkIDs)
			} else if len(incident) > 0 {
				dangling := make([]uuid.UUID, len(incident))
				for i, l := range incident {
					dangling[i] = l.ID
				}
				graphErr = apperr.GraphWriteFailure(apperr.ErrGraphNotFound, memoryIDs, channelIDs, dangling)
				failure := graphErr.(*apperr.Error)
				failure.Message = "PG 已保存，但仍有关系引用已删除端点，请核对返回的关系 ID"
				failure.Details.(*apperr.WriteResultDetails).Suggestion = "图中已移除目标节点；先修复 PG 中的悬空关系，勿重复提交原删除请求"
			}
		}
	}
	if pgErr == nil {
		return graphErr
	}
	details := &apperr.WriteResultDetails{Stage: "sync_graph", Outcome: "pg_partial", PGOutcome: "partial", GraphOutcome: "synced", MemoryIDs: memoryIDs, ChannelIDs: channelIDs, LinkIDs: linkIDs, Suggestion: "部分对象已保存，请按 ID 核对，勿重放整批请求"}
	if graphErr != nil {
		var failure *apperr.Error
		if errors.As(graphErr, &failure) {
			if known, ok := failure.Details.(*apperr.WriteResultDetails); ok {
				details.LinkIDs = known.LinkIDs
				details.Suggestion = known.Suggestion
			}
		}
		details.GraphOutcome = "unknown"
	}
	notFoundCode := apperr.CodeResourceNotFound
	if kind == "memory" {
		notFoundCode = apperr.CodeMemoryNotFound
	}
	code, message, _, _ := apperr.Resolve(pgErr, notFoundCode)
	return &apperr.Error{Code: code, Message: message + "；PG 部分写入，图结果见详情", Details: details, Cause: errors.Join(pgErr, graphErr)}
}

func directGraphState(ctx context.Context, db *gorm.DB, kind string, id uuid.UUID) (any, error) {
	if kind == "channel" {
		p, err := ChannelProperties(ctx, db, id)
		if err != nil || p == nil {
			return nil, err
		}
		return p, nil
	}
	if kind == "link" {
		rows, err := link.NewLinkService(link.NewLinkRepository(db)).GetBatchAnyStatus(ctx, nil, []uuid.UUID{id})
		if err != nil || len(rows) == 0 {
			return nil, err
		}
		return rows[0], nil
	}
	p, err := MemoryProperties(ctx, db, id)
	if err != nil || p == nil {
		return nil, err
	}
	return p, nil
}

func UniqueIDs(ids []uuid.UUID) []uuid.UUID {
	seen := make(map[uuid.UUID]bool, len(ids))
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
