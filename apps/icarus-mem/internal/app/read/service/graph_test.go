package service

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/FalkorDB/falkordb-go/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/read/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/config"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/graphstore"
)

type graphReadFunc func(context.Context, string, map[string]any) (*falkordb.QueryResult, error)

func (f graphReadFunc) Read(ctx context.Context, q string, p map[string]any) (*falkordb.QueryResult, error) {
	return f(ctx, q, p)
}

func graphIDs(ids []uuid.UUID) (*falkordb.QueryResult, error) {
	rows := make([]any, 0, len(ids))
	for _, id := range ids {
		rows = append(rows, []any{[]any{int64(falkordb.VALUE_STRING), id.String()}})
	}
	return falkordb.QueryResultNew(&falkordb.Graph{}, []any{[]any{[]any{int64(falkordb.COLUMN_SCALAR), "id"}}, rows, []any{}})
}

// 图只返回投影中存在的关系 ID，PG 替身仅响应批量 ID 查询；逐层 PG 邻接查询立即失败。
func graphFixture(t *testing.T, memories []memory.Memory, channels []channel.Channel, links []link.Link, projected []uuid.UUID) (*GraphReadService, *int) {
	t.Helper()
	db := newReadTestDB(t)
	_ = db.Callback().Query().After("gorm:query").Register("test:graph_batches", func(d *gorm.DB) {
		ids := map[uuid.UUID]bool{}
		for _, v := range d.Statement.Vars {
			if id, ok := v.(uuid.UUID); ok {
				ids[id] = true
			}
		}
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			for _, m := range memories {
				visible := m.Status == "active" || (m.Status == "archived" && containsArg(d.Statement.Vars, "archived"))
				if ids[m.ID] && visible {
					*dest = append(*dest, m)
				}
			}
		case *[]channel.Channel:
			for _, ch := range channels {
				if ids[ch.ID] && ch.Status == "active" {
					*dest = append(*dest, ch)
				}
			}
		case *[]link.Link:
			if strings.Contains(d.Statement.SQL.String(), "from_ref") || strings.Contains(d.Statement.SQL.String(), "to_ref") {
				t.Fatal("关系遍历不得逐层查询 PG")
			}
			for _, l := range links {
				if ids[l.ID] && l.Status == "active" {
					*dest = append(*dest, l)
				}
			}
		case *[]event.Event:
			for _, m := range memories {
				if ids[m.ID] {
					*dest = append(*dest, event.Event{MemoryID: m.ID, Content: "事件详情"})
				}
			}
		}
	})
	calls := 0
	svc := newTestGraphReadService(db)
	svc.graph = graphReadFunc(func(ctx context.Context, q string, p map[string]any) (*falkordb.QueryResult, error) {
		calls++
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("图读取必须有阶段预算")
		}
		if strings.Contains(q, "RETURN s.id AS id") {
			return graphIDs([]uuid.UUID{p["id"].(uuid.UUID)})
		}
		return graphIDs(projected)
	})
	return svc, &calls
}

func containsArg(values []any, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

func TestGraphLinksUsesProjectedTopologyAndBatchDetails(t *testing.T) {
	a, b, c, d := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	e1, e2, e3 := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	mems := []memory.Memory{{ID: a, Kind: "event", Status: "active"}, {ID: b, Kind: "event", Status: "active"}, {ID: c, Kind: "event", Status: "active"}, {ID: d, Kind: "event", Status: "active"}}
	links := []link.Link{{ID: e1, FromKind: "memory", FromRef: a, ToKind: "memory", ToRef: b, Category: "related", Status: "active"}, {ID: e2, FromKind: "memory", FromRef: b, ToKind: "memory", ToRef: c, Category: "related", Status: "active"}, {ID: e3, FromKind: "memory", FromRef: a, ToKind: "memory", ToRef: d, Category: "related", Status: "active"}}
	svc, calls := graphFixture(t, mems, nil, links, []uuid.UUID{e1, e2})
	resp, err := svc.SearchLinks(context.Background(), dto.LinkSearchRequest{AnchorKind: "memory", AnchorID: a, Direction: "out", Depth: 3, Limit: 10})
	if err != nil || len(resp.Neighbors) != 2 || len(resp.Edges) != 2 || *calls != 2 {
		t.Fatalf("图投影/批量详情错误: %+v calls=%d err=%v", resp, *calls, err)
	}
	if resp.Neighbors[0].Memory.ID != b || resp.Neighbors[0].Depth != 1 || resp.Neighbors[1].Memory.ID != c || resp.Neighbors[1].Depth != 2 || resp.Neighbors[0].Detail == nil {
		t.Fatalf("跳数或详情错误: %+v", resp.Neighbors)
	}
}

func TestGraphEvolutionVisibilityDirectionsAndCycles(t *testing.T) {
	a, b, c, d := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	e1, e2, e3, e4 := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	mems := []memory.Memory{{ID: a, Kind: "event", Status: "active"}, {ID: b, Kind: "event", Status: "archived"}, {ID: c, Kind: "event", Status: "active"}, {ID: d, Kind: "event", Status: "deleted"}}
	ls := []link.Link{{ID: e1, FromKind: "memory", FromRef: a, ToKind: "memory", ToRef: b, Category: "evolution", Status: "active"}, {ID: e2, FromKind: "memory", FromRef: b, ToKind: "memory", ToRef: c, Category: "evolution", Status: "active"}, {ID: e3, FromKind: "memory", FromRef: c, ToKind: "memory", ToRef: a, Category: "evolution", Status: "active"}, {ID: e4, FromKind: "memory", FromRef: a, ToKind: "memory", ToRef: d, Category: "evolution", Status: "active"}}
	for _, tc := range []struct {
		dir     string
		archive bool
		count   int
		depth   int
	}{{"forward", false, 1, 0}, {"forward", true, 3, 1}, {"backward", false, 2, -1}, {"both", true, 3, 1}} {
		svc, _ := graphFixture(t, mems, nil, ls, []uuid.UUID{e1, e2, e3, e4})
		resp, err := svc.SearchEvolution(context.Background(), dto.EvolutionSearchRequest{MemoryID: a, Direction: tc.dir, MaxDepth: 5, IncludeArchived: tc.archive})
		if err != nil || len(resp.Nodes) != tc.count {
			t.Fatalf("方向 %s archive=%v: %+v %v", tc.dir, tc.archive, resp, err)
		}
		if len(resp.Nodes) > 1 && resp.Nodes[1].Depth != tc.depth {
			t.Fatalf("有符号深度错误: %+v", resp.Nodes)
		}
	}
}

func TestGraphLinksFiltersInactiveBridgeAndCategories(t *testing.T) {
	a, b, ch := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	e1, e2, e3 := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	mems := []memory.Memory{{ID: a, Kind: "event", Status: "active"}, {ID: b, Kind: "event", Status: "active"}}
	ls := []link.Link{{ID: e1, FromKind: "memory", FromRef: a, ToKind: "channel", ToRef: ch, Category: "membership", Status: "active"}, {ID: e2, FromKind: "channel", FromRef: ch, ToKind: "memory", ToRef: b, Category: "related", Status: "active"}, {ID: e3, FromKind: "memory", FromRef: a, ToKind: "memory", ToRef: b, Category: "identity", Status: "active"}}
	svc, _ := graphFixture(t, mems, []channel.Channel{{ID: ch, Status: "archived"}}, ls, []uuid.UUID{e1, e2, e3})
	resp, err := svc.SearchLinks(context.Background(), dto.LinkSearchRequest{AnchorKind: "memory", AnchorID: a, Categories: []string{"membership", "related"}, Direction: "both", Depth: 3, Limit: 10})
	if err != nil || len(resp.Neighbors) != 0 || resp.Neighbors == nil || len(resp.Edges) != 0 {
		t.Fatalf("不得穿过 inactive Channel 或不匹配关系: %+v %v", resp, err)
	}
}

func TestGraphNodeTruncationAndChannelAnchor(t *testing.T) {
	root := uuid.Must(uuid.NewV7())
	var mems []memory.Memory
	var ls []link.Link
	var projected []uuid.UUID
	for i := 0; i < 120; i++ {
		id, e := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
		mems = append(mems, memory.Memory{ID: id, Kind: "event", Status: "active"})
		ls = append(ls, link.Link{ID: e, FromKind: "memory", FromRef: id, ToKind: "channel", ToRef: root, Category: "membership", Status: "active"})
		projected = append(projected, e)
	}
	svc, calls := graphFixture(t, mems, []channel.Channel{{ID: root, Status: "active"}}, ls, projected)
	resp, err := svc.SearchLinks(context.Background(), dto.LinkSearchRequest{AnchorKind: "channel", AnchorID: root, Direction: "in", Depth: 1, Limit: 100})
	if err != nil || len(resp.Neighbors) != 100 || !resp.Truncated || *calls != 2 {
		t.Fatalf("节点截断失败: %+v %v", resp, err)
	}
}

// TestGraphReadIntegration 使用显式指定的隔离 FalkorDB；仅创建随机名称的新图。
func TestGraphReadIntegration(t *testing.T) {
	address := os.Getenv("ICARUS_MEM_TEST_GRAPH_ADDRESS")
	if address == "" {
		t.Skip("未指定隔离 FalkorDB 地址")
	}
	graphName := "read_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	client, err := graphstore.Open(context.Background(), config.FalkorDB{Address: address, Graph: graphName, MaxRetries: -1, DialTimeout: time.Second, ReadTimeout: time.Second, WriteTimeout: time.Second}, graphstore.WithDefaultTimeout(3*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	a, b, c, d, ch := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	e1, e2, e3, e4, e5 := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	mems := []memory.Memory{{ID: a, Kind: "event", Status: "active"}, {ID: b, Kind: "event", Status: "active"}, {ID: c, Kind: "event", Status: "active"}, {ID: d, Kind: "event", Status: "deleted"}}
	ls := []link.Link{{ID: e1, FromKind: "memory", FromRef: a, ToKind: "memory", ToRef: b, Category: "evolution", Status: "active"}, {ID: e2, FromKind: "memory", FromRef: b, ToKind: "memory", ToRef: c, Category: "evolution", Status: "active"}, {ID: e3, FromKind: "memory", FromRef: a, ToKind: "memory", ToRef: d, Category: "evolution", Status: "active"}, {ID: e4, FromKind: "memory", FromRef: d, ToKind: "memory", ToRef: c, Category: "evolution", Status: "active"}, {ID: e5, FromKind: "memory", FromRef: b, ToKind: "channel", ToRef: ch, Category: "membership", Status: "active"}}
	for _, m := range mems {
		if _, err := graphstore.MergeNodeWithLabel(context.Background(), client, "Memory", map[string]any{"id": m.ID, "status": m.Status}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := graphstore.MergeNodeWithLabel(context.Background(), client, "Channel", map[string]any{"id": ch, "status": "active"}); err != nil {
		t.Fatal(err)
	}
	for _, l := range ls {
		toLabel := "Memory"
		if l.ToKind == "channel" {
			toLabel = "Channel"
		}
		if _, err := graphstore.MergeEdge(context.Background(), client, graphstore.NodeRef{Label: "Memory", ID: l.FromRef}, graphstore.NodeRef{Label: toLabel, ID: l.ToRef}, "LINK", "id", l.GraphProperties()); err != nil {
			t.Fatal(err)
		}
	}
	svc, _ := graphFixture(t, mems, []channel.Channel{{ID: ch, Status: "active"}}, ls, nil)
	svc.graph = client
	for _, tc := range []struct {
		root      uuid.UUID
		direction string
		want      int
		depth     int
	}{{a, "forward", 3, 2}, {c, "backward", 3, -2}, {a, "both", 3, 2}} {
		resp, err := svc.SearchEvolution(context.Background(), dto.EvolutionSearchRequest{MemoryID: tc.root, Direction: tc.direction, MaxDepth: 3})
		if err != nil || len(resp.Nodes) != tc.want || resp.Nodes[2].Depth != tc.depth {
			t.Fatalf("真实图演化查询错误: %+v %v", resp, err)
		}
	}
	resp, err := svc.SearchLinks(context.Background(), dto.LinkSearchRequest{AnchorKind: "memory", AnchorID: a, Direction: "out", Depth: 2, Limit: 10})
	if err != nil || len(resp.Neighbors) != 3 {
		t.Fatalf("省略 category 的真实图读取错误: %+v %v", resp, err)
	}
	resp, err = svc.SearchLinks(context.Background(), dto.LinkSearchRequest{AnchorKind: "channel", AnchorID: ch, Categories: []string{"membership"}, Direction: "in", Depth: 1, Limit: 10})
	if err != nil || len(resp.Neighbors) != 1 || resp.Neighbors[0].Memory.ID != b {
		t.Fatalf("主题入向查询错误: %+v %v", resp, err)
	}
	// 图候选本身也不能包含经过 deleted 节点的关系，不能只靠 PG 末端过滤。
	snapshot, err := svc.loadGraph(context.Background(), "memory", a, nil, "out", 2, []string{"active"}, false)
	if err != nil || len(snapshot.links) != 3 {
		t.Fatalf("图路径可见性约束错误: %+v %v", snapshot, err)
	}
	for _, l := range snapshot.links {
		if l.ID == e3 || l.ID == e4 {
			t.Fatal("图穿过 deleted 节点")
		}
	}

	// 在同一临时图的独立区域构造高分支图，验证引擎执行受预算约束。
	denseRoot := uuid.Must(uuid.NewV7())
	_, err = client.Exec(context.Background(), `CREATE (s:Memory {id: $id,status:'active'})
WITH s UNWIND range(1,40) AS i CREATE (n:Memory {id: 'dense_'+toString(i),status:'active'})
WITH s,collect(n) AS ns UNWIND ns AS a CREATE (s)-[:LINK {id:'root_'+a.id,status:'active',category:'evolution'}]->(a)
WITH DISTINCT ns UNWIND ns AS a UNWIND ns AS b WITH a,b WHERE a <> b
CREATE (a)-[:LINK {id:a.id+'_'+b.id,status:'active',category:'evolution'}]->(b)`, map[string]any{"id": denseRoot})
	if err != nil {
		t.Fatal(err)
	}
	denseSvc, _ := graphFixture(t, []memory.Memory{{ID: denseRoot, Kind: "event", Status: "active"}}, nil, nil, nil)
	traversals := 0
	denseSvc.graph = graphReadFunc(func(ctx context.Context, q string, p map[string]any) (*falkordb.QueryResult, error) {
		if strings.Contains(q, "MATCH p=") {
			traversals++
		}
		return client.Read(ctx, q, p)
	})
	denseSvc.graphTimeout = 50 * time.Millisecond
	start := time.Now()
	_, err = denseSvc.SearchEvolution(context.Background(), dto.EvolutionSearchRequest{MemoryID: denseRoot, Direction: "forward", MaxDepth: 10})
	if !errors.Is(err, context.DeadlineExceeded) || traversals != 1 || time.Since(start) > 2*time.Second {
		t.Fatalf("高分支读取未受预算约束: %v traversals=%d elapsed=%v", err, traversals, time.Since(start))
	}
}

func TestGraphEdgeBudgetAndMalformedResult(t *testing.T) {
	id := uuid.Must(uuid.NewV7())
	for _, tc := range []struct {
		name   string
		result func() (*falkordb.QueryResult, error)
		code   int
	}{
		{"edge_budget", func() (*falkordb.QueryResult, error) {
			ids := make([]uuid.UUID, graphEdgeBudget+1)
			for i := range ids {
				ids[i] = uuid.Must(uuid.NewV7())
			}
			return graphIDs(ids)
		}, apperr.CodeServiceUnavailable},
		{"invalid_id", func() (*falkordb.QueryResult, error) {
			return falkordb.QueryResultNew(&falkordb.Graph{}, []any{[]any{[]any{int64(falkordb.COLUMN_SCALAR), "id"}}, []any{[]any{[]any{int64(falkordb.VALUE_STRING), "bad"}}}, []any{}})
		}, apperr.CodeGraphStoreError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, _ := graphFixture(t, []memory.Memory{{ID: id, Kind: "event", Status: "active"}}, nil, nil, nil)
			svc.graph = graphReadFunc(func(_ context.Context, q string, _ map[string]any) (*falkordb.QueryResult, error) {
				if strings.Contains(q, "RETURN s.id AS id") {
					return graphIDs([]uuid.UUID{id})
				}
				return tc.result()
			})
			_, err := svc.SearchLinks(context.Background(), dto.LinkSearchRequest{AnchorKind: "memory", AnchorID: id, Direction: "both", Depth: 3, Limit: 100})
			code, _, _, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
			if code != tc.code {
				t.Fatalf("应明确返回错误而非部分成功: %d %v", code, err)
			}
		})
	}
}

func TestEvolutionHundredNodeTruncation(t *testing.T) {
	root := uuid.Must(uuid.NewV7())
	mems := []memory.Memory{{ID: root, Kind: "event", Status: "active"}}
	var ls []link.Link
	var projected []uuid.UUID
	for i := 0; i < 105; i++ {
		id, e := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
		mems = append(mems, memory.Memory{ID: id, Kind: "event", Status: "active"})
		ls = append(ls, link.Link{ID: e, FromKind: "memory", FromRef: root, ToKind: "memory", ToRef: id, Category: "evolution", Status: "active"})
		projected = append(projected, e)
	}
	svc, _ := graphFixture(t, mems, nil, ls, projected)
	resp, err := svc.SearchEvolution(context.Background(), dto.EvolutionSearchRequest{MemoryID: root, Direction: "forward", MaxDepth: 2})
	if err != nil || len(resp.Nodes) != 100 || len(resp.Edges) != 99 || !resp.Truncated {
		t.Fatalf("演化图截断失败: %+v %v", resp, err)
	}
}

func TestGraphReadMissingRootFailureAndCancellation(t *testing.T) {
	id := uuid.Must(uuid.NewV7())
	for _, tc := range []struct {
		name string
		read graphReadFunc
		want int
	}{
		{"missing_projection", func(context.Context, string, map[string]any) (*falkordb.QueryResult, error) { return graphIDs(nil) }, apperr.CodeServiceUnavailable},
		{"graph_error", func(context.Context, string, map[string]any) (*falkordb.QueryResult, error) {
			return nil, apperr.New(apperr.CodeGraphStoreError, "图不可用", nil)
		}, apperr.CodeGraphStoreError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, _ := graphFixture(t, []memory.Memory{{ID: id, Kind: "event", Status: "active"}}, nil, nil, nil)
			svc.graph = tc.read
			_, err := svc.SearchLinks(context.Background(), dto.LinkSearchRequest{AnchorKind: "memory", AnchorID: id, Direction: "both", Depth: 1, Limit: 10})
			code, _, _, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
			if code != tc.want {
				t.Fatalf("错误契约: %d %v", code, err)
			}
		})
	}
	svc, _ := graphFixture(t, []memory.Memory{{ID: id, Kind: "event", Status: "active"}}, nil, nil, nil)
	svc.graph = graphReadFunc(func(ctx context.Context, _ string, _ map[string]any) (*falkordb.QueryResult, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	svc.graphTimeout = time.Millisecond
	_, err := svc.SearchLinks(context.Background(), dto.LinkSearchRequest{AnchorKind: "memory", AnchorID: id, Direction: "both", Depth: 1, Limit: 10})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("超时必须传播: %v", err)
	}
	svc.graph = nil
	if _, err = svc.SearchEvolution(context.Background(), dto.EvolutionSearchRequest{MemoryID: id, Direction: "forward", MaxDepth: 1}); err == nil {
		t.Fatal("未配置图必须报错")
	}
	svc, _ = graphFixture(t, nil, nil, nil, nil)
	_, err = svc.SearchLinks(context.Background(), dto.LinkSearchRequest{AnchorKind: "memory", AnchorID: id, Direction: "both", Depth: 1, Limit: 10})
	code, _, _, _ := apperr.Resolve(err, apperr.CodeServiceUnavailable)
	if code != apperr.CodeMemoryNotFound {
		t.Fatalf("PG 根缺失应为 not found: %v", err)
	}
}
