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

func compactStatsResult(stat string) []any {
	return []any{
		[]any{stat, "Query internal execution time: 0.1 milliseconds"},
	}
}

func TestMergePropertyMapPreservesExplicitNull(t *testing.T) {
	exec := &fakeExecutor{doFn: func(_ context.Context, args ...any) (any, error) {
		query := args[2].(string)
		if !strings.Contains(query, "SET n +=") || !strings.Contains(query, "content: null") {
			t.Fatalf("应复用增量 MERGE 并传递清空属性: %s", query)
		}
		return compactScalarRowsResult([]string{"props"}, [][]any{{compactMapCell(map[string]any{"id": "m1", "kind": "event"})}}), nil
	}}
	client := newClientWithExecutor("test", exec)
	props := map[string]any{"id": "m1", "kind": "event", "content": nil}
	got, err := MergeNodeWithLabel(context.Background(), client, "Memory", props)
	if err != nil || got["id"] != "m1" {
		t.Fatalf("属性集合写入失败: %v %v", got, err)
	}
	if _, err := MergeNodeWithLabel(context.Background(), client, "Memory", map[string]any{"id": ""}); err == nil {
		t.Fatal("空 ID 不得写入")
	}
}

func TestCreateAndMergeNode(t *testing.T) {
	id := uuid.MustParse("01900000-0000-7000-8000-000000000031")
	exec := &fakeExecutor{
		doFn: func(_ context.Context, args ...any) (any, error) {
			return compactScalarRowsResult([]string{"props"}, [][]any{
				{compactMapCell(map[string]any{
					"id":     id.String(),
					"kind":   "entity",
					"score":  float64(0.8),
					"count":  int64(3),
					"active": true,
				})},
			}), nil
		},
	}
	client := newClientWithExecutor("icarus_mem", exec)

	input := sampleNode{ID: id, Kind: "entity", Score: 0.8, Count: 3, Active: true}
	created, err := CreateNode(context.Background(), client, input)
	if err != nil {
		t.Fatalf("CreateNode 失败: %v", err)
	}
	if created.ID != id || created.Kind != "entity" || created.Count != 3 {
		t.Fatalf("CreateNode 返回解码错误: %+v", created)
	}
	if !strings.Contains(exec.calls[0].args[2].(string), "CREATE (n:Sample") {
		t.Fatalf("期望生成 CREATE 语句，实际: %v", exec.calls[0].args[2])
	}

	merged, err := MergeNode(context.Background(), client, input)
	if err != nil || merged.ID != id {
		t.Fatalf("MergeNode 失败: %v (%+v)", err, merged)
	}
	if !strings.Contains(exec.calls[1].args[2].(string), "MERGE (n:Sample {id:") {
		t.Fatalf("期望生成 MERGE 语句，实际: %v", exec.calls[1].args[2])
	}

	if _, err := CreateNode(context.Background(), client, plainNode{ID: "p1", Name: "alice"}); !errors.Is(err, apperr.ErrInvalidGraphIdentifier) {
		t.Fatalf("未实现 GraphNoder 且无显式 label 应返回 ErrInvalidGraphIdentifier，实际 %v", err)
	}
	if _, err := MergeNodeWithLabel(context.Background(), client, "Person", plainNode{ID: "p1", Name: "alice"}); err != nil {
		t.Fatalf("MergeNodeWithLabel 失败: %v", err)
	}
}

func TestMergeNodesBatchGuards(t *testing.T) {
	exec := &fakeExecutor{}
	client := newClientWithExecutor("icarus_mem", exec)

	if _, err := MergeNodes[sampleNode](context.Background(), client, nil); err == nil {
		t.Fatal("空切片必须被拒绝")
	}
	tooMany := make([]sampleNode, 101)
	for i := range tooMany {
		tooMany[i] = sampleNode{ID: uuid.Must(uuid.NewV7()), Kind: "entity"}
	}
	if _, err := MergeNodes(context.Background(), client, tooMany); err == nil {
		t.Fatal("超过 100 条必须被拒绝")
	}

	dupID := uuid.MustParse("01900000-0000-7000-8000-000000000041")
	if _, err := MergeNodes(context.Background(), client, []sampleNode{{ID: dupID, Kind: "a"}, {ID: dupID, Kind: "b"}}); err == nil {
		t.Fatal("批量中重复主键必须被拒绝")
	}
	if len(exec.calls) != 0 {
		t.Fatal("前置校验失败不应执行底层调用")
	}

	id1 := uuid.MustParse("01900000-0000-7000-8000-000000000042")
	id2 := uuid.MustParse("01900000-0000-7000-8000-000000000043")
	exec.doFn = func(_ context.Context, args ...any) (any, error) {
		return compactScalarRowsResult([]string{"props"}, [][]any{
			{compactMapCell(map[string]any{"id": id1.String(), "kind": "k1"})},
			{compactMapCell(map[string]any{"id": id2.String(), "kind": "k2"})},
		}), nil
	}
	got, err := MergeNodes(context.Background(), client, []sampleNode{{ID: id1, Kind: "k1"}, {ID: id2, Kind: "k2"}})
	if err != nil || len(got) != 2 || got[0].ID != id1 || got[1].ID != id2 {
		t.Fatalf("MergeNodes 失败: got=%+v err=%v", got, err)
	}
	if !strings.Contains(exec.calls[0].args[2].(string), "UNWIND $items AS row MERGE (n:Sample {id: row.id})") {
		t.Fatalf("期望 UNWIND MERGE 语句，实际: %v", exec.calls[0].args[2])
	}
}

func TestGetAndFindNodes(t *testing.T) {
	exec := &fakeExecutor{
		doFn: func(_ context.Context, args ...any) (any, error) {
			return compactScalarRowsResult([]string{"props"}, nil), nil
		},
	}
	client := newClientWithExecutor("icarus_mem", exec)

	_, err := GetNode[sampleNode](context.Background(), client, uuid.MustParse("01900000-0000-7000-8000-000000000051"))
	if !errors.Is(err, apperr.ErrGraphNotFound) {
		t.Fatalf("未命中节点期望 ErrGraphNotFound，实际 %v", err)
	}
	if exec.calls[0].args[0] != "GRAPH.RO_QUERY" {
		t.Fatalf("GetNode 必须使用只读查询，实际 %v", exec.calls[0].args[0])
	}

	items, err := FindNodes[sampleNode](context.Background(), client, map[string]any{"kind": "entity"}, 10)
	if err != nil || items == nil || len(items) != 0 {
		t.Fatalf("空查询应返回非 nil 空切片且无错误: items=%#v err=%v", items, err)
	}
	if _, err := FindNodes[sampleNode](context.Background(), client, map[string]any{"bad field": "x"}, 10); !errors.Is(err, apperr.ErrInvalidGraphIdentifier) {
		t.Fatalf("非法过滤键应返回 ErrInvalidGraphIdentifier，实际 %v", err)
	}
}

func TestUpdateAndDeleteNode(t *testing.T) {
	var lastQuery string
	exec := &fakeExecutor{
		doFn: func(_ context.Context, args ...any) (any, error) {
			lastQuery = args[2].(string)
			if strings.Contains(lastQuery, "RETURN count(n)") {
				return compactScalarRowsResult([]string{"updated"}, [][]any{{compactScalarCell(int64(0))}}), nil
			}
			return compactStatsResult(falkordb.NODES_DELETED + ": 0"), nil
		},
	}
	client := newClientWithExecutor("icarus_mem", exec)
	id := uuid.MustParse("01900000-0000-7000-8000-000000000061")

	if err := UpdateNode(context.Background(), client, "Sample", id, nil); err == nil {
		t.Fatal("空 fields 更新必须被拒绝")
	}
	if err := UpdateNode(context.Background(), client, "Sample", id, map[string]any{"bad key": 1}); !errors.Is(err, apperr.ErrInvalidGraphIdentifier) {
		t.Fatalf("非法更新键必须返回 ErrInvalidGraphIdentifier，实际 %v", err)
	}
	if err := UpdateNode(context.Background(), client, "Sample", id, map[string]any{"score": 0, "note": nil}); !errors.Is(err, apperr.ErrGraphNotFound) {
		t.Fatalf("未命中更新期望 ErrGraphNotFound，实际 %v", err)
	}

	exec.doFn = func(_ context.Context, args ...any) (any, error) {
		lastQuery = args[2].(string)
		if strings.Contains(lastQuery, "RETURN count(n)") {
			return compactScalarRowsResult([]string{"updated"}, [][]any{{compactScalarCell(int64(1))}}), nil
		}
		return compactStatsResult(falkordb.NODES_DELETED + ": 1"), nil
	}
	if err := UpdateNode(context.Background(), client, "Sample", id, map[string]any{"score": 0, "active": false, "note": nil}); err != nil {
		t.Fatalf("UpdateNode 失败: %v", err)
	}
	if !strings.Contains(lastQuery, "score: 0") || !strings.Contains(lastQuery, "active: false") || !strings.Contains(lastQuery, "note: null") {
		t.Fatalf("UpdateNode 必须保留零值与 null: %s", lastQuery)
	}

	if err := DeleteNode(context.Background(), client, "Sample", id, false); err != nil {
		t.Fatalf("DeleteNode 失败: %v", err)
	}
	if !strings.Contains(lastQuery, "DELETE n") || strings.Contains(lastQuery, "DETACH DELETE") {
		t.Fatalf("非 detach 期望 DELETE n，实际 %s", lastQuery)
	}
	if err := DeleteNode(context.Background(), client, "Sample", id, true); err != nil {
		t.Fatalf("DETACH DeleteNode 失败: %v", err)
	}
	if !strings.Contains(lastQuery, "DETACH DELETE n") {
		t.Fatalf("detach 期望 DETACH DELETE n，实际 %s", lastQuery)
	}
}

type customIDNode struct {
	Code string `graph:"code,id"`
	Name string `graph:"name"`
}

func (customIDNode) GraphLabel() string { return "CustomItem" }

func TestCustomNodeIDLifecycle(t *testing.T) {
	var queries []string
	exec := &fakeExecutor{
		doFn: func(_ context.Context, args ...any) (any, error) {
			q := args[2].(string)
			queries = append(queries, q)
			switch {
			case strings.Contains(q, "RETURN count(n)"):
				return compactScalarRowsResult([]string{"updated"}, [][]any{{compactScalarCell(int64(1))}}), nil
			case strings.Contains(q, "DELETE n"):
				return compactStatsResult(falkordb.NODES_DELETED + ": 1"), nil
			default:
				return compactScalarRowsResult([]string{"props"}, [][]any{
					{compactMapCell(map[string]any{"code": "k-1", "name": "v1"})},
				}), nil
			}
		},
	}
	client := newClientWithExecutor("icarus_mem", exec)
	item := customIDNode{Code: "k-1", Name: "v1"}

	if _, err := CreateNode(context.Background(), client, item); err != nil {
		t.Fatalf("CreateNode 失败: %v", err)
	}
	if _, err := MergeNode(context.Background(), client, item); err != nil {
		t.Fatalf("MergeNode 失败: %v", err)
	}
	if got, err := GetNode[customIDNode](context.Background(), client, "k-1"); err != nil || got.Code != "k-1" {
		t.Fatalf("GetNode 失败: got=%+v err=%v", got, err)
	}
	ref := NodeRef{Label: "CustomItem", IDProp: "code", ID: "k-1"}
	if err := UpdateNodeRef(context.Background(), client, ref, map[string]any{"name": "v2"}); err != nil {
		t.Fatalf("UpdateNodeRef 失败: %v", err)
	}
	if err := DeleteNodeRef(context.Background(), client, ref, false); err != nil {
		t.Fatalf("DeleteNodeRef 失败: %v", err)
	}

	if !strings.Contains(queries[3], "{code: $id}") || !strings.Contains(queries[4], "{code: $id}") {
		t.Fatalf("自定义主键 Update/Delete 必须按 {code: $id} 匹配，实际: %v %v", queries[3], queries[4])
	}
}
