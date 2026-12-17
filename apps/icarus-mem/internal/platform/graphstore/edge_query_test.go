package graphstore

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/FalkorDB/falkordb-go/v2"
	"github.com/google/uuid"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
)

func TestCreateAndMergeEdgeAndMissingEndpoints(t *testing.T) {
	fromID := uuid.MustParse("01900000-0000-7000-8000-000000000101")
	toID := uuid.MustParse("01900000-0000-7000-8000-000000000102")
	edgeID := uuid.MustParse("01900000-0000-7000-8000-000000000103")
	from := NodeRef{Label: "Memory", ID: fromID}
	to := NodeRef{Label: "Channel", ID: toID}

	exec := &fakeExecutor{
		doFn: func(_ context.Context, args ...any) (any, error) {
			return compactScalarRowsResult([]string{"props"}, nil), nil
		},
	}
	client := newClientWithExecutor("icarus_mem", exec)
	props := sampleEdgeProps{ID: edgeID, Category: "membership", Weight: 1.0}

	if _, err := CreateEdge(context.Background(), client, from, to, "IN_CHANNEL", props); !errors.Is(err, apperr.ErrGraphNotFound) {
		t.Fatalf("端点缺失时 CreateEdge 必须返回 ErrGraphNotFound，实际 %v", err)
	}
	if _, err := MergeEdge(context.Background(), client, from, to, "IN_CHANNEL", "id", props); !errors.Is(err, apperr.ErrGraphNotFound) {
		t.Fatalf("端点缺失时 MergeEdge 必须返回 ErrGraphNotFound，实际 %v", err)
	}
	if _, err := MergeEdge(context.Background(), client, from, to, "IN_CHANNEL", "missing_key", props); err == nil {
		t.Fatal("matchKey 不存在于属性中时必须报错")
	}

	exec.doFn = func(_ context.Context, args ...any) (any, error) {
		return compactScalarRowsResult([]string{"props"}, [][]any{
			{compactMapCell(map[string]any{"id": edgeID.String(), "category": "membership", "weight": float64(1.0)})},
		}), nil
	}
	got, err := CreateEdge(context.Background(), client, from, to, "IN_CHANNEL", props)
	if err != nil || got.ID != edgeID || got.Category != "membership" {
		t.Fatalf("CreateEdge 失败: got=%+v err=%v", got, err)
	}
	if !strings.Contains(exec.calls[len(exec.calls)-1].args[2].(string), "CREATE (a)-[r:IN_CHANNEL $props]->(b)") {
		t.Fatalf("CreateEdge Cypher 异常: %v", exec.calls[len(exec.calls)-1].args[2])
	}

	got, err = MergeEdge(context.Background(), client, from, to, "IN_CHANNEL", "", props)
	if err != nil || got.ID != edgeID {
		t.Fatalf("无 matchKey MergeEdge 失败: %+v %v", got, err)
	}
	if !strings.Contains(exec.calls[len(exec.calls)-1].args[2].(string), "MERGE (a)-[r:IN_CHANNEL]->(b)") {
		t.Fatalf("MergeEdge Cypher 异常: %v", exec.calls[len(exec.calls)-1].args[2])
	}
}

func TestMergeEdgesBatch(t *testing.T) {
	exec := &fakeExecutor{}
	client := newClientWithExecutor("icarus_mem", exec)
	from := NodeRef{Label: "Memory", ID: uuid.MustParse("01900000-0000-7000-8000-000000000201")}
	to := NodeRef{Label: "Channel", ID: uuid.MustParse("01900000-0000-7000-8000-000000000202")}

	if err := MergeEdges[sampleEdgeProps](context.Background(), client, "IN_CHANNEL", "id", nil); err == nil {
		t.Fatal("空边列表必须拒绝")
	}
	tooMany := make([]EdgeInput[sampleEdgeProps], 101)
	if err := MergeEdges(context.Background(), client, "IN_CHANNEL", "id", tooMany); err == nil {
		t.Fatal("超过 100 条边必须拒绝")
	}

	exec.doFn = func(_ context.Context, args ...any) (any, error) {
		return compactScalarRowsResult([]string{"merged"}, [][]any{{compactScalarCell(int64(0))}}), nil
	}
	batch := []EdgeInput[sampleEdgeProps]{
		{From: from, To: to, Props: sampleEdgeProps{ID: uuid.MustParse("01900000-0000-7000-8000-000000000203"), Category: "membership", Weight: 1}},
	}
	if err := MergeEdges(context.Background(), client, "IN_CHANNEL", "id", batch); !errors.Is(err, apperr.ErrGraphNotFound) {
		t.Fatalf("批量建边存在缺失端点时期望 ErrGraphNotFound，实际 %v", err)
	}

	exec.doFn = func(_ context.Context, args ...any) (any, error) {
		return compactScalarRowsResult([]string{"merged"}, [][]any{{compactScalarCell(int64(1))}}), nil
	}
	if err := MergeEdges(context.Background(), client, "IN_CHANNEL", "id", batch); err != nil {
		t.Fatalf("MergeEdges 成功场景失败: %v", err)
	}
	cypher := exec.calls[len(exec.calls)-1].args[2].(string)
	if !strings.Contains(cypher, "UNWIND range(0, size($items)-1) AS idx") || !strings.Contains(cypher, "all(x IN perRow WHERE size(x.matched) = 1)") {
		t.Fatalf("MergeEdges 必须按行验证精确端点匹配，避免聚合计数凑数，实际: %s", cypher)
	}
}

func TestGetUpdateDeleteEdge(t *testing.T) {
	edgeID := uuid.MustParse("01900000-0000-7000-8000-000000000301")
	from := NodeRef{Label: "Memory", ID: uuid.MustParse("01900000-0000-7000-8000-000000000302")}
	to := NodeRef{Label: "Channel", ID: uuid.MustParse("01900000-0000-7000-8000-000000000303")}

	var lastQuery string
	exec := &fakeExecutor{
		doFn: func(_ context.Context, args ...any) (any, error) {
			lastQuery = args[2].(string)
			if args[0] == "GRAPH.RO_QUERY" {
				return compactScalarRowsResult([]string{"props"}, nil), nil
			}
			if strings.Contains(lastQuery, "RETURN count(r)") {
				return compactScalarRowsResult([]string{"updated"}, [][]any{{compactScalarCell(int64(0))}}), nil
			}
			return compactStatsResult(falkordb.RELATIONSHIPS_DELETED + ": 0"), nil
		},
	}
	client := newClientWithExecutor("icarus_mem", exec)

	if _, err := GetEdge[sampleEdgeProps](context.Background(), client, "IN_CHANNEL", "", edgeID); !errors.Is(err, apperr.ErrGraphNotFound) {
		t.Fatalf("GetEdge 未命中期望 ErrGraphNotFound，实际 %v", err)
	}
	if err := UpdateEdge(context.Background(), client, "IN_CHANNEL", "", edgeID, nil); err == nil {
		t.Fatal("UpdateEdge 空字段必须被拒绝")
	}
	if err := UpdateEdge(context.Background(), client, "IN_CHANNEL", "", edgeID, map[string]any{"weight": 0, "description": nil}); !errors.Is(err, apperr.ErrGraphNotFound) {
		t.Fatalf("UpdateEdge 未命中期望 ErrGraphNotFound，实际 %v", err)
	}
	if err := DeleteEdge(context.Background(), client, NodeRef{}, NodeRef{}, "IN_CHANNEL", "", edgeID); !errors.Is(err, apperr.ErrGraphNotFound) {
		t.Fatalf("DeleteEdge 未命中期望 ErrGraphNotFound，实际 %v", err)
	}

	exec.doFn = func(_ context.Context, args ...any) (any, error) {
		lastQuery = args[2].(string)
		if args[0] == "GRAPH.RO_QUERY" {
			return compactScalarRowsResult([]string{"props"}, [][]any{
				{compactMapCell(map[string]any{"id": edgeID.String(), "category": "membership", "weight": float64(0.5)})},
			}), nil
		}
		if strings.Contains(lastQuery, "RETURN count(r)") {
			return compactScalarRowsResult([]string{"updated"}, [][]any{{compactScalarCell(int64(1))}}), nil
		}
		return compactStatsResult(falkordb.RELATIONSHIPS_DELETED + ": 1"), nil
	}
	got, err := GetEdge[sampleEdgeProps](context.Background(), client, "IN_CHANNEL", "", edgeID)
	if err != nil || got.ID != edgeID {
		t.Fatalf("GetEdge 失败: %+v %v", got, err)
	}
	if err := UpdateEdge(context.Background(), client, "IN_CHANNEL", "", edgeID, map[string]any{"weight": 0, "description": nil}); err != nil {
		t.Fatalf("UpdateEdge 失败: %v", err)
	}
	if !strings.Contains(lastQuery, "weight: 0") || !strings.Contains(lastQuery, "description: null") {
		t.Fatalf("UpdateEdge 必须保留零值与 null: %s", lastQuery)
	}
	if err := DeleteEdge(context.Background(), client, from, to, "IN_CHANNEL", "", nil); err != nil {
		t.Fatalf("按端点 DeleteEdge 失败: %v", err)
	}
}

func TestNeighborsAndQueryRows(t *testing.T) {
	startID := uuid.MustParse("01900000-0000-7000-8000-000000000401")
	targetID := uuid.MustParse("01900000-0000-7000-8000-000000000402")

	exec := &fakeExecutor{
		doFn: func(_ context.Context, args ...any) (any, error) {
			q := args[2].(string)
			if strings.Contains(q, "node_props") {
				return compactScalarRowsResult([]string{"node_props", "rel_type", "edge_props", "dir"}, [][]any{
					{
						compactMapCell(map[string]any{"id": targetID.String(), "kind": "entity"}),
						compactScalarCell("RELATED"),
						compactMapCell(map[string]any{"weight": float64(0.9)}),
						compactScalarCell("out"),
					},
				}), nil
			}
			return compactScalarRowsResult([]string{"cnt"}, [][]any{{compactScalarCell(int64(7))}}), nil
		},
	}
	client := newClientWithExecutor("icarus_mem", exec)

	neighbors, err := Neighbors[sampleNode](context.Background(), client, NodeRef{Label: "Sample", ID: startID}, "RELATED", DirectionBoth, "Sample", 10)
	if err != nil || len(neighbors) != 1 {
		t.Fatalf("Neighbors 失败: len=%d err=%v", len(neighbors), err)
	}
	if neighbors[0].Node.ID != targetID || neighbors[0].RelType != "RELATED" || neighbors[0].Direction != DirectionOut || neighbors[0].EdgeProps["weight"] != float64(0.9) {
		t.Fatalf("Neighbors 解码错误: %+v", neighbors[0])
	}

	if _, err := Neighbors[sampleNode](context.Background(), client, NodeRef{Label: "Sample", ID: startID}, "", Direction("invalid"), "", 10); err == nil {
		t.Fatal("非法 Direction 必须报错")
	}

	if _, err := QueryRows[int64](context.Background(), client, true, "RETURN 1 AS cnt", nil, nil); err == nil {
		t.Fatal("nil scan 函数必须报错")
	}
	rows, err := QueryRows(context.Background(), client, true, "MATCH (n:Sample) RETURN count(n) AS cnt", nil, func(r *falkordb.Record) (int64, error) {
		v, _ := r.Get("cnt")
		return toInt64(v)
	})
	if err != nil || len(rows) != 1 || rows[0] != 7 {
		t.Fatalf("QueryRows 失败: rows=%v err=%v", rows, err)
	}
	if exec.calls[len(exec.calls)-1].args[0] != "GRAPH.RO_QUERY" {
		t.Fatal("readOnly=true 必须走 GRAPH.RO_QUERY")
	}
	scan := func(r *falkordb.Record) (int64, error) { v, _ := r.Get("cnt"); return toInt64(v) }
	rows, err = ReadRows(context.Background(), client, "RETURN 7 AS cnt", nil, scan)
	if err != nil || len(rows) != 1 || rows[0] != 7 || exec.calls[len(exec.calls)-1].args[0] != "GRAPH.RO_QUERY" {
		t.Fatalf("只读扫描失败: %v %v", rows, err)
	}
	if _, err := ReadRows[int64](context.Background(), (*Client)(nil), "RETURN 1", nil, scan); err == nil {
		t.Fatal("nil 只读客户端必须返回错误")
	}
	rows, err = QueryRows(context.Background(), client, false, "RETURN 7 AS cnt", nil, scan)
	if err != nil || len(rows) != 1 || rows[0] != 7 || exec.calls[len(exec.calls)-1].args[0] != "GRAPH.QUERY" {
		t.Fatalf("原写模式扫描不得退化成只读: %v %v", rows, err)
	}
}
