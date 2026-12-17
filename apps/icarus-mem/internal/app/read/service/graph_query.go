package service

import (
	"context"
	"fmt"
	"sort"

	"github.com/FalkorDB/falkordb-go/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/read/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/graphstore"
)

// 限制一次读取的拓扑规模；超出预算明确报错，不以不完整子图冒充完整结果。
const graphEdgeBudget = 10000

type graphSnapshot struct {
	links    []link.Link
	memories map[uuid.UUID]memory.Memory
	channels map[uuid.UUID]channel.Channel
}

// incident 只筛选已批量读回的内存拓扑，不查询数据库。
func (g *graphSnapshot) incident(kind string, ids []uuid.UUID, categories []string, direction string) []link.Link {
	set := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	out := make([]link.Link, 0)
	for _, l := range g.links {
		if len(categories) > 0 {
			allowed := false
			for _, c := range categories {
				if l.Category == c {
					allowed = true
					break
				}
			}
			if !allowed {
				continue
			}
		}
		from := l.FromKind == kind && set[l.FromRef]
		to := l.ToKind == kind && set[l.ToRef]
		if (direction != "in" && from) || (direction != "out" && to) {
			out = append(out, l)
		}
	}
	return out
}

// loadGraph 由 FalkorDB 发现有界多跳关系，PG 按关系和端点 ID 批量核验当前状态。
// 图缺失的关系不会被 PG 补召回；后续 BFS 只在这份内存拓扑上执行。
func (s *GraphReadService) loadGraph(ctx context.Context, kind string, id uuid.UUID, categories []string, direction string, depth int, statuses []string, memoryOnly bool) (*graphSnapshot, error) {
	if kind != "memory" && kind != "channel" || depth < 1 || depth > 10 || (direction != "in" && direction != "out" && direction != "both") {
		return nil, dto.InvalidArgError("link", nil, "graph", "图遍历参数无效", "", gorm.ErrInvalidData)
	}
	ctx, cancel := context.WithTimeout(ctx, s.graphTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	label := "Memory"
	if kind == "channel" {
		label = "Channel"
	}
	rootQuery := fmt.Sprintf("MATCH (s:%s {id: $id}) RETURN s.id AS id", label)
	roots, err := graphstore.ReadRows(ctx, s.graph, rootQuery, map[string]any{"id": id}, scanGraphID)
	if err != nil {
		return nil, err
	}
	if len(roots) != 1 || roots[0] != id {
		return nil, apperr.New(apperr.CodeServiceUnavailable, "图中缺少起点投影，请核对图同步状态", nil)
	}
	pattern := fmt.Sprintf("(s:%s {id: $id})-[:LINK*1..%d]-(t)", label, depth)
	if direction == "out" {
		pattern = fmt.Sprintf("(s:%s {id: $id})-[:LINK*1..%d]->(t)", label, depth)
	}
	if direction == "in" {
		pattern = fmt.Sprintf("(s:%s {id: $id})<-[:LINK*1..%d]-(t)", label, depth)
	}
	visibility := "((n:Memory AND n.status IN $statuses) OR (n:Channel AND n.status = 'active'))"
	if memoryOnly {
		visibility = "(n:Memory AND n.status IN $statuses)"
	}
	query := fmt.Sprintf(`MATCH p=%s
WHERE all(n IN nodes(p) WHERE %s)
  AND all(e IN relationships(p) WHERE e.status = 'active' AND (size($categories) = 0 OR e.category IN $categories))
UNWIND relationships(p) AS r
RETURN DISTINCT r.id AS id LIMIT $limit`, pattern, visibility)
	ids, err := graphstore.ReadRows(ctx, s.graph, query, map[string]any{"id": id, "categories": categories, "statuses": statuses, "limit": graphEdgeBudget + 1}, scanGraphID)
	if err != nil {
		return nil, err
	}
	if len(ids) > graphEdgeBudget {
		return nil, apperr.New(apperr.CodeServiceUnavailable, "图关系超过单次查询预算，请缩小深度或关系类别", nil)
	}
	g := &graphSnapshot{memories: map[uuid.UUID]memory.Memory{}, channels: map[uuid.UUID]channel.Channel{}}
	var memIDs, chIDs []uuid.UUID
	for _, chunk := range chunkUUIDs(uniqueUUIDSlice(ids), 100) {
		rows, err := s.link.GetBatch(ctx, nil, chunk)
		if err != nil {
			return nil, err
		}
		for _, l := range rows {
			if l.Status != "active" {
				continue
			}
			g.links = append(g.links, l)
			for _, endpoint := range []struct {
				kind string
				id   uuid.UUID
			}{{l.FromKind, l.FromRef}, {l.ToKind, l.ToRef}} {
				if endpoint.kind == "memory" {
					memIDs = append(memIDs, endpoint.id)
				} else if endpoint.kind == "channel" {
					chIDs = append(chIDs, endpoint.id)
				}
			}
		}
	}
	g.memories, err = fetchMemoriesByStatuses(ctx, s.memory, memIDs, statuses)
	if err != nil {
		return nil, err
	}
	for _, chunk := range chunkUUIDs(uniqueUUIDSlice(chIDs), 100) {
		rows, err := s.channel.GetBatch(ctx, nil, chunk)
		if err != nil {
			return nil, err
		}
		for _, ch := range rows {
			g.channels[ch.ID] = ch
		}
	}
	// 与原 PG 邻接查询相同，按关系 ID 保证每层发现次序稳定。
	sort.Slice(g.links, func(i, j int) bool { return g.links[i].ID.String() < g.links[j].ID.String() })
	return g, nil
}

func scanGraphID(record *falkordb.Record) (uuid.UUID, error) {
	raw, ok := record.Get("id")
	value, valid := raw.(string)
	id, err := uuid.Parse(value)
	if !ok || !valid || err != nil || id == uuid.Nil {
		return uuid.Nil, fmt.Errorf("%w: 图关系或节点 ID 无效", apperr.ErrGraphStore)
	}
	return id, nil
}
