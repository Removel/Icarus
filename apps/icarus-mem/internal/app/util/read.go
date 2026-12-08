// Package util 提供对象图写、PG 读回和直接入口核对函数，不管理业务事务或网络重试。
package util

import (
	"context"
	"maps"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/entity"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/rule"
)

// MemoryProperties 读取最终主副表，缺失副表的适用字段显式置 nil，以便 Merge 清除旧属性。
func MemoryProperties(ctx context.Context, db *gorm.DB, id uuid.UUID) (map[string]any, error) {
	rows, err := memory.NewMemoryService(memory.NewMemoryRepository(db)).GetBatchAnyStatus(ctx, nil, []uuid.UUID{id})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	m := rows[0]
	props := m.GraphProperties()
	var detail map[string]any
	switch m.Kind {
	case "event":
		detail = (event.Event{}).GraphProperties()
		for key := range detail {
			detail[key] = nil
		}
		rows, e := event.NewEventService(event.NewEventRepository(db)).GetBatch(ctx, nil, []uuid.UUID{id})
		if e != nil {
			return nil, e
		}
		if len(rows) > 0 {
			detail = rows[0].GraphProperties()
		}
	case "rule":
		detail = (rule.Rule{}).GraphProperties()
		for key := range detail {
			detail[key] = nil
		}
		rows, e := rule.NewRuleService(rule.NewRuleRepository(db)).GetBatch(ctx, nil, []uuid.UUID{id})
		if e != nil {
			return nil, e
		}
		if len(rows) > 0 {
			detail = rows[0].GraphProperties()
		}
	case "entity":
		detail = (entity.Entity{}).GraphProperties()
		for key := range detail {
			detail[key] = nil
		}
		rows, e := entity.NewEntityService(entity.NewEntityRepository(db)).GetBatch(ctx, nil, []uuid.UUID{id})
		if e != nil {
			return nil, e
		}
		if len(rows) > 0 {
			detail = rows[0].GraphProperties()
		}
	case "knowledge":
		detail = (knowledge.Knowledge{}).GraphProperties()
		for key := range detail {
			detail[key] = nil
		}
		rows, e := knowledge.NewKnowledgeService(knowledge.NewKnowledgeRepository(db)).GetBatch(ctx, nil, []uuid.UUID{id})
		if e != nil {
			return nil, e
		}
		if len(rows) > 0 {
			detail = rows[0].GraphProperties()
		}
	default:
		return nil, gorm.ErrInvalidData
	}
	maps.Copy(props, detail)
	return props, nil
}

func ChannelProperties(ctx context.Context, db *gorm.DB, id uuid.UUID) (map[string]any, error) {
	rows, err := channel.NewChannelService(channel.NewChannelRepository(db)).GetBatchAnyStatus(ctx, nil, []uuid.UUID{id})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0].GraphProperties(), nil
}

func Link(ctx context.Context, db *gorm.DB, id uuid.UUID) (*link.Link, error) {
	rows, err := link.NewLinkService(link.NewLinkRepository(db)).GetBatchAnyStatus(ctx, nil, []uuid.UUID{id})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}
