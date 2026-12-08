package util

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/graphstore"
)

// WriteMemoryNodes 读回记忆主副表并复用图存储库写节点，不管理事务或重试。
func WriteMemoryNodes(ctx context.Context, db *gorm.DB, graph graphstore.Writer, ids []uuid.UUID) error {
	for _, id := range UniqueIDs(ids) {
		props, err := MemoryProperties(ctx, db, id)
		if err != nil {
			return err
		}
		if props == nil {
			err = graphstore.DeleteNode(ctx, graph, "Memory", id, true)
		} else {
			_, err = graphstore.MergeNodeWithLabel(ctx, graph, "Memory", props)
		}
		if err != nil && !errors.Is(err, apperr.ErrGraphNotFound) {
			return err
		}
		if props != nil && err != nil {
			return err
		}
	}
	return nil
}

// WriteChannelNodes 只处理主题节点，不执行记忆业务变更。
func WriteChannelNodes(ctx context.Context, db *gorm.DB, graph graphstore.Writer, ids []uuid.UUID) error {
	for _, id := range UniqueIDs(ids) {
		props, err := ChannelProperties(ctx, db, id)
		if err != nil {
			return err
		}
		if props == nil {
			err = graphstore.DeleteNode(ctx, graph, "Channel", id, true)
		} else {
			_, err = graphstore.MergeNodeWithLabel(ctx, graph, "Channel", props)
		}
		if err != nil && !errors.Is(err, apperr.ErrGraphNotFound) {
			return err
		}
		if props != nil && err != nil {
			return err
		}
	}
	return nil
}

// WriteLinkEdges 补齐真实端点后复用库函数合并关系；不存在的删除视为成功。
func WriteLinkEdges(ctx context.Context, db *gorm.DB, graph graphstore.Writer, ids []uuid.UUID) error {
	for _, id := range UniqueIDs(ids) {
		item, err := Link(ctx, db, id)
		if err != nil {
			return err
		}
		if item == nil {
			err = graphstore.DeleteEdge(ctx, graph, graphstore.NodeRef{}, graphstore.NodeRef{}, "LINK", "id", id)
			if err != nil && !errors.Is(err, apperr.ErrGraphNotFound) {
				return err
			}
			continue
		}
		from, to := graphstore.NodeRef{ID: item.FromRef}, graphstore.NodeRef{ID: item.ToRef}
		for i, kind := range []string{item.FromKind, item.ToKind} {
			endpoint := &from
			if i == 1 {
				endpoint = &to
			}
			endpointID := endpoint.ID.(uuid.UUID)
			var props map[string]any
			switch kind {
			case "memory":
				endpoint.Label = "Memory"
				props, err = MemoryProperties(ctx, db, endpointID)
			case "channel":
				endpoint.Label = "Channel"
				props, err = ChannelProperties(ctx, db, endpointID)
			default:
				return gorm.ErrInvalidData
			}
			if err != nil {
				return err
			}
			if props == nil {
				return apperr.ErrGraphNotFound
			}
			if _, err = graphstore.MergeNodeWithLabel(ctx, graph, endpoint.Label, props); err != nil {
				return err
			}
		}
		if _, err = graphstore.MergeEdge(ctx, graph, from, to, "LINK", "id", item.GraphProperties()); err != nil {
			return err
		}
	}
	return nil
}
