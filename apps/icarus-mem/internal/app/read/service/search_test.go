package service

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/pgvector/pgvector-go"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/read/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

// TestSearchModesIntegration 仅在显式指定隔离 PG 时执行，在随机 schema 中使用真实筛选和向量 SQL。
func TestSearchModesIntegration(t *testing.T) {
	dsn := os.Getenv("ICARUS_MEM_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("未指定隔离 PostgreSQL DSN")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = pool.Close() })
	if err := db.Exec("CREATE EXTENSION IF NOT EXISTS vector").Error; err != nil {
		t.Fatal(err)
	}
	schema := "search_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if err := db.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("SET search_path TO " + schema + ",public").Error; err != nil {
		t.Fatal(err)
	}
	migration, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "migrations", "0001_init.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(string(migration)).Error; err != nil {
		t.Fatal(err)
	}
	ch := uuid.Must(uuid.NewV7())
	if err := db.Create(&channel.Channel{ID: ch, Name: "测试主题", Status: "active"}).Error; err != nil {
		t.Fatal(err)
	}
	var good, legacy, wrongDim, archived uuid.UUID
	for i, tc := range []struct {
		status, tier, tag string
		member            bool
		vec               *pgvector.Vector
	}{
		{"active", "short", "db", true, vectorPtr(1, 0, 0)},
		{"active", "short", "db", true, nil},
		{"active", "short", "db", true, vectorPtr(1, 0)},
		{"archived", "short", "db", true, vectorPtr(1, 0, 0)},
		{"deleted", "short", "db", true, vectorPtr(1, 0, 0)},
		{"active", "long", "db", true, vectorPtr(1, 0, 0)},
		{"active", "short", "other", true, vectorPtr(1, 0, 0)},
		{"active", "short", "db", false, vectorPtr(1, 0, 0)},
	} {
		id := uuid.Must(uuid.NewV7())
		switch i {
		case 0:
			good = id
		case 1:
			legacy = id
		case 2:
			wrongDim = id
		case 3:
			archived = id
		}
		m := memory.Memory{ID: id, Kind: "knowledge", Status: tc.status, Tier: tc.tier, Importance: 1, SourceTrust: 1, Source: "test", Embedding: tc.vec}
		if err := db.Create(&m).Error; err != nil {
			t.Fatal(err)
		}
		k := knowledge.Knowledge{MemoryID: id, Title: "部署配置", Description: "部署", Tags: []string{tc.tag}, DocumentPath: "test.md", DocumentRevision: "test", ContentHash: "test"}
		if err := db.Create(&k).Error; err != nil {
			t.Fatal(err)
		}
		if tc.member {
			l := link.Link{ID: uuid.Must(uuid.NewV7()), FromKind: "memory", FromRef: id, ToKind: "channel", ToRef: ch, Category: "membership", Description: "测试", Status: "active", Source: "test"}
			if err := db.Create(&l).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	svc := newTestSearchService(db)
	// The list endpoint must apply membership and visibility before counting and paging.
	seen := map[uuid.UUID]bool{}
	for page := 1; page <= 2; page++ {
		res, err := svc.ChannelMemories(t.Context(), ch, dto.ChannelPage{Kind: "knowledge", Tier: "short", Page: page, Limit: 2})
		if err != nil || res.Total != 4 || len(res.Items) != 2 {
			t.Fatalf("page %d: %+v %v", page, res, err)
		}
		for _, item := range res.Items {
			if seen[item.Memory.ID] || item.Detail == nil || item.Memory.Embedding != nil {
				t.Fatal("duplicated or malformed item")
			}
			seen[item.Memory.ID] = true
		}
	}
	if !seen[good] || !seen[legacy] || !seen[wrongDim] || seen[archived] {
		t.Fatal("wrong active members")
	}
	arch, err := svc.ChannelMemories(t.Context(), ch, dto.ChannelPage{Status: "archived"})
	if err != nil || arch.Total != 1 || arch.Items[0].Memory.ID != archived {
		t.Fatal("wrong archived members", err)
	}
	if _, err := svc.ChannelMemories(t.Context(), uuid.New(), dto.ChannelPage{}); err == nil {
		t.Fatal("missing channel unexpectedly returned all records")
	}
	for _, mode := range []string{"keyword", "vector", "hybrid"} {
		resp, err := svc.Search(context.Background(), dto.SearchRequest{Mode: mode, Query: "部署", Kinds: []string{"knowledge"}, ChannelID: &ch, Tiers: []string{"short"}, Tags: []string{"db"}, TopK: 20, VecWeight: 0.7, TextWeight: 0.3}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		want := map[uuid.UUID]bool{good: true}
		if mode != "vector" {
			want[legacy] = true
			want[wrongDim] = true
		}
		if len(resp.Items) != len(want) {
			t.Fatalf("模式 %s 未保持复合过滤: %+v want=%v", mode, resp.Items, want)
		}
		for _, item := range resp.Items {
			if !want[item.Memory.ID] {
				t.Fatalf("模式 %s 越界候选: %+v", mode, item)
			}
		}
		resp, err = svc.Search(context.Background(), dto.SearchRequest{Mode: mode, Query: "部署", Kinds: []string{"knowledge"}, ChannelID: &ch, Tiers: []string{"short"}, Tags: []string{"db"}, IncludeArchived: true, TopK: 20, VecWeight: 0.7, TextWeight: 0.3}, time.Now())
		if err != nil || len(resp.Items) != len(want)+1 {
			t.Fatalf("模式 %s 归档过滤错误: %+v %v", mode, resp, err)
		}
		seen := false
		for _, item := range resp.Items {
			if item.Memory.ID == archived {
				seen = true
			}
		}
		if !seen {
			t.Fatal("include_archived 未包含归档条目")
		}
	}
	// A large channel has one early match. Newer matches outside it must not
	// consume the keyword candidate window. Within it, people outrank the attribute.
	for _, sql := range []string{
		`INSERT INTO memory (id,kind,tier,importance,source_trust,source,embedding)
		 SELECT ('00000000-0000-4000-8000-' || lpad(i::text,12,'0'))::uuid, 'entity','long',
		        CASE WHEN i=1 THEN 0.1 ELSE 1 END,1,'test','[1,0,0]'::vector FROM generate_series(1,2501) i`,
		`INSERT INTO entity (memory_id,node_type,attr_key,attr_value)
		 SELECT id,'attribute','星野偏好','"火车"'::jsonb FROM memory WHERE kind='entity' ORDER BY id LIMIT 1`,
		`INSERT INTO entity (memory_id,node_type,name,entity_type)
		 SELECT id,'entity',CASE WHEN right(id::text, 12)::int>501 THEN '星野火车' ELSE '星野' END,'person'
		 FROM memory WHERE kind='entity' ORDER BY id OFFSET 1`,
		`INSERT INTO link (id,from_kind,from_ref,to_kind,to_ref,category,description,source)
		 SELECT gen_random_uuid(),'memory',id,'channel','` + ch.String() + `','membership','测试','test'
		 FROM memory WHERE kind='entity' ORDER BY id LIMIT 501`,
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	attribute := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	t.Run("large channel keyword", func(t *testing.T) {
		res, err := svc.Search(t.Context(), dto.SearchRequest{Query: "火车", ChannelID: &ch, Kinds: []string{"entity"}, Mode: "keyword", TopK: 1}, time.Now())
		if err != nil || len(res.Items) != 1 || res.Items[0].Memory.ID != attribute {
			t.Fatalf("主题内的唯一命中被其他主题挤出：%v %v", res, err)
		}
	})
	for _, mode := range []string{"keyword", "vector", "hybrid"} {
		t.Run("attribute "+mode, func(t *testing.T) {
			req, err := dto.DecodeSearchRequest(strings.NewReader(`{"query":"星野","channel_id":"` + ch.String() + `","kinds":["entity"],"entity_view":"attribute","mode":"` + mode + `","top_k":1}`))
			if err != nil {
				t.Fatal(err)
			}
			res, err := svc.Search(t.Context(), req, time.Now())
			if err != nil || len(res.Items) != 1 || res.Items[0].Memory.ID != attribute {
				t.Fatalf("实体子类应在召回前生效：%v %v", res, err)
			}
		})
	}
	// 同一真实数据库验证无 embedding 的纯关键词通路。
	svc.embedder = nil
	if resp, err := svc.Search(context.Background(), dto.SearchRequest{Mode: "keyword", Query: "部署", TopK: 1}, time.Now()); err != nil || len(resp.Items) != 1 {
		t.Fatalf("无模型关键词查询失败: %+v %v", resp, err)
	}
	t.Logf("真实 PG 隔离 schema=%s", schema)
}

func vectorPtr(values ...float32) *pgvector.Vector { v := pgvector.NewVector(values); return &v }

func TestSearchModesRecallAndScoring(t *testing.T) {
	for _, tc := range []struct {
		mode                       string
		embed, text, vector        int
		want, wantText, wantVector float64
	}{
		{"keyword", 0, 1, 0, 0.25, 0.5, 0},
		{"vector", 1, 0, 1, 0.5, 0, 1},
		{"hybrid", 1, 1, 1, 0.425, 0.5, 1},
		{"", 1, 1, 1, 0.425, 0.5, 1},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			for _, weights := range [][2]float64{{0.7, 0.3}, {0, 1}} {
				db := newReadTestDB(t)
				svc := newTestSearchService(db)
				id := uuid.Must(uuid.NewV7())
				v := pgvector.NewVector([]float32{1, 0, 0})
				untrusted := pgvector.NewVector([]float32{0, 1, 0})
				embedCalls, textCalls, vectorCalls := 0, 0, 0
				svc.embedder = embedFunc(func(_ context.Context, texts []string) ([][]float32, error) {
					embedCalls++
					if len(texts) != 1 || texts[0] != "部署 配置" {
						t.Fatalf("生成文本错误: %v", texts)
					}
					return [][]float32{{1, 0, 0}}, nil
				})
				_ = db.Callback().Query().After("gorm:query").Register("test:modes", func(d *gorm.DB) {
					switch dest := d.Statement.Dest.(type) {
					case *[]uuid.UUID:
						if strings.Contains(d.Statement.SQL.String(), "ILIKE") {
							textCalls++
						}
						*dest = []uuid.UUID{id}
					case *[]memory.Memory:
						if strings.Contains(d.Statement.SQL.String(), "embedding <=>") {
							vectorCalls++
						}
						*dest = []memory.Memory{{ID: id, Kind: "event", Status: "active", Importance: 1, SourceTrust: 1, Embedding: &v}}
					case *[]event.Event:
						*dest = []event.Event{{MemoryID: id, Content: "部署"}}
					}
				})
				resp, err := svc.Search(context.Background(), dto.SearchRequest{Mode: tc.mode, Query: "部署 配置", QueryEmbedding: &untrusted, Kinds: []string{"event"}, TopK: 10, VecWeight: weights[0], TextWeight: weights[1]}, time.Now())
				if err != nil || len(resp.Items) != 1 {
					t.Fatalf("模式 %q: resp=%+v err=%v", tc.mode, resp, err)
				}
				if embedCalls != tc.embed || textCalls != tc.text || vectorCalls != tc.vector {
					t.Fatalf("模式 %q 调用错误: embed/text/vector=%d/%d/%d", tc.mode, embedCalls, textCalls, vectorCalls)
				}
				want := tc.want
				if (tc.mode == "hybrid" || tc.mode == "") && weights[0] == 0 {
					want = 0.25
				}
				item := resp.Items[0]
				if math.Abs(item.Score-want) > 1e-9 || item.ScoreBreakdown.Text != tc.wantText || item.ScoreBreakdown.Vector != tc.wantVector {
					t.Fatalf("模式 %q 分数错误: %+v want=%v", tc.mode, item, want)
				}
			}
		})
	}
}

func TestKeywordSearchWithoutEmbedder(t *testing.T) {
	for _, configured := range []bool{false, true} {
		svc := newTestSearchService(newReadTestDB(t))
		svc.embedder = nil
		if configured {
			svc.embedder = embedFunc(func(context.Context, []string) ([][]float32, error) {
				t.Fatal("关键词搜索不得调用 embedding")
				return nil, nil
			})
		}
		resp, err := svc.Search(context.Background(), dto.SearchRequest{Mode: "keyword", Query: "部署", TopK: 10}, time.Now())
		if err != nil || resp.Items == nil || len(resp.Items) != 0 {
			t.Fatalf("关键词空结果错误: %+v %v", resp, err)
		}
	}
}

func TestSearchInvalidModeBeforeDependencies(t *testing.T) {
	db := newReadTestDB(t)
	svc := newTestSearchService(db)
	svc.embedder = embedFunc(func(context.Context, []string) ([][]float32, error) {
		t.Fatal("非法模式不得调用模型")
		return nil, nil
	})
	_ = db.Callback().Query().Before("gorm:query").Register("test:no_query", func(*gorm.DB) { t.Fatal("非法模式不得查询数据库") })
	_, err := svc.Search(context.Background(), dto.SearchRequest{Mode: "bad", Query: "部署", TopK: 10}, time.Now())
	code, _, _, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
	if code != apperr.CodeInvalidArgument {
		t.Fatalf("非法模式应返回参数错误: %v", err)
	}
}

func TestSearchGeneratesQueryEmbedding(t *testing.T) {
	for _, fail := range []bool{false, true} {
		db := newReadTestDB(t)
		svc := newTestSearchService(db)
		calls := 0
		svc.embedder = embedFunc(func(_ context.Context, texts []string) ([][]float32, error) {
			calls++
			if len(texts) != 1 || texts[0] != "查询正文" {
				t.Fatalf("错误查询文本: %v", texts)
			}
			if fail {
				return nil, apperr.New(apperr.CodeServiceUnavailable, "生成失败", nil)
			}
			return [][]float32{{1, 2, 3}}, nil
		})
		vectorQuery := false
		_ = db.Callback().Query().After("gorm:query").Register("test:generated_query", func(d *gorm.DB) {
			if strings.Contains(d.Statement.SQL.String(), "embedding <=>") {
				for _, value := range d.Statement.Vars {
					if vec, ok := value.(pgvector.Vector); ok && len(vec.Slice()) == 3 && vec.Slice()[1] == 2 {
						vectorQuery = true
					}
				}
			}
		})
		_, err := svc.Search(context.Background(), dto.SearchRequest{Query: "查询正文", TopK: 10, Kinds: []string{"event"}, VecWeight: 0.7, TextWeight: 0.3}, time.Now())
		if calls != 1 || (fail && err == nil) || (!fail && (err != nil || !vectorQuery)) {
			t.Fatalf("查询未使用后端向量或未传播失败: calls=%d vector=%v err=%v", calls, vectorQuery, err)
		}
	}
}

func TestShallowRecallBootstrapAndTurnIsolation(t *testing.T) {
	chID := uuid.MustParse("019b6fc0-0000-7000-8000-000000000031")
	mShort := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	mNeighbor := uuid.MustParse("019b6fc0-0000-7000-8000-000000000012")
	mLong := uuid.MustParse("019b6fc0-0000-7000-8000-000000000013")
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	db := newReadTestDB(t)
	_ = db.Callback().Query().After("gorm:query").Register("test:sq", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]channel.Channel:
			*dest = []channel.Channel{{ID: chID, Name: "工作", Status: "active"}}
		case *[]link.Link:
			sqlStr := d.Statement.SQL.String()
			if strings.Contains(sqlStr, "to_kind = $") && !strings.Contains(sqlStr, "from_kind = $") {
				*dest = []link.Link{{ID: uuid.Must(uuid.NewV7()), FromKind: "memory", FromRef: mShort, ToKind: "channel", ToRef: chID, Category: "membership"}}
			} else {
				// 必须排除 membership 边，只返回 related 邻居
				for _, v := range d.Statement.Vars {
					if v == "membership" {
						t.Fatalf("turn 扩展 1 跳不得查询 membership 边: %s %v", sqlStr, d.Statement.Vars)
					}
				}
				*dest = []link.Link{{ID: uuid.Must(uuid.NewV7()), FromKind: "memory", FromRef: mShort, ToKind: "memory", ToRef: mNeighbor, Category: "related"}}
			}
		case *[]memory.Memory:
			if strings.Contains(d.Statement.SQL.String(), "id IN") && !strings.Contains(d.Statement.SQL.String(), "tier IN") {
				*dest = []memory.Memory{{ID: mNeighbor, Kind: "event", Status: "active", Tier: "mid", Importance: 0.7, SourceTrust: 1.0, CreatedAt: now}}
			} else {
				*dest = []memory.Memory{{ID: mShort, Kind: "event", Status: "active", Tier: "short", Importance: 0.9, SourceTrust: 1.0, CreatedAt: now}}
			}
		case *[]event.Event:
			*dest = []event.Event{
				{MemoryID: mShort, Content: "部署 Postgres"},
				{MemoryID: mNeighbor, Content: "Postgres 索引配置"},
				{MemoryID: mLong, Content: "长期规则"},
			}
		}
	})

	svc := newTestSearchService(db)
	resp, err := svc.ShallowRecall(context.Background(), dto.ShallowRecallRequest{
		ChannelID:  chID,
		Mode:       "turn",
		Query:      "Postgres",
		TopK:       10,
		ExpandHops: 1,
		VecWeight:  0.7,
		TextWeight: 0.3,
	}, now)
	if err != nil || len(resp.Items) != 2 {
		t.Fatalf("turn 浅召回失败: resp=%+v err=%v", resp, err)
	}
	if resp.Items[0].Hop == nil || *resp.Items[0].Hop != 0 {
		t.Fatalf("种子记忆应为 hop=0: %+v", resp.Items[0])
	}
	_ = mLong

	// 空 channel 成员时返回 200 + []
	dbEmpty := newReadTestDB(t)
	_ = dbEmpty.Callback().Query().After("gorm:query").Register("test:sqe", func(d *gorm.DB) {
		if dest, ok := d.Statement.Dest.(*[]channel.Channel); ok {
			*dest = []channel.Channel{{ID: chID, Status: "active"}}
		}
	})
	respEmpty, err := newTestSearchService(dbEmpty).ShallowRecall(context.Background(), dto.ShallowRecallRequest{
		ChannelID: chID, Mode: "bootstrap", TopK: 20, VecWeight: 0.7, TextWeight: 0.3,
	}, now)
	if err != nil || respEmpty.Items == nil || len(respEmpty.Items) != 0 {
		t.Fatalf("空 channel 期望 [] 而非报错: resp=%+v err=%v", respEmpty, err)
	}

	// channel 不存在 -> 100004
	dbMiss := newReadTestDB(t)
	_, err = newTestSearchService(dbMiss).ShallowRecall(context.Background(), dto.ShallowRecallRequest{
		ChannelID: chID, Mode: "bootstrap", TopK: 20, VecWeight: 0.7, TextWeight: 0.3,
	}, now)
	code, _, _, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
	if code != apperr.CodeResourceNotFound {
		t.Fatalf("channel 不存在期望 100004, got %d", code)
	}
}

func TestUnifiedSearchCombinesVectorAndTextWithFallback(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	mEv := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	mKn := uuid.MustParse("019b6fc0-0000-7000-8000-000000000012")
	v := pgvector.NewVector([]float32{1, 0, 0})
	db := newReadTestDB(t)
	_ = db.Callback().Query().After("gorm:query").Register("test:usq", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]uuid.UUID:
			if d.Statement.Table == "event" {
				*dest = []uuid.UUID{mEv}
			} else if d.Statement.Table == "knowledge" {
				*dest = []uuid.UUID{mKn}
			}
		case *[]memory.Memory:
			if strings.Contains(d.Statement.SQL.String(), "embedding <=>") {
				*dest = []memory.Memory{{ID: mEv, Kind: "event", Status: "active", Tier: "short", Importance: 0.8, SourceTrust: 1.0, Embedding: &v, CreatedAt: now}}
			} else {
				*dest = []memory.Memory{
					{ID: mEv, Kind: "event", Status: "active", Tier: "short", Importance: 0.8, SourceTrust: 1.0, Embedding: &v, CreatedAt: now},
					{ID: mKn, Kind: "knowledge", Status: "active", Tier: "long", Importance: 0.8, SourceTrust: 1.0, Embedding: nil, CreatedAt: now},
				}
			}
		case *[]event.Event:
			*dest = []event.Event{{MemoryID: mEv, Content: "PgVector 配置"}}
		case *[]knowledge.Knowledge:
			*dest = []knowledge.Knowledge{{MemoryID: mKn, Title: "PgVector 指南", Description: "无向量知识"}}
		}
	})

	resp, err := newTestSearchService(db).Search(context.Background(), dto.SearchRequest{
		Query:      "PgVector",
		Kinds:      []string{"event", "knowledge"},
		TopK:       10,
		VecWeight:  0.7,
		TextWeight: 0.3,
	}, now)
	if err != nil || resp.TotalCandidates != 2 || len(resp.Items) != 2 {
		t.Fatalf("统一检索必须同时保留向量命中与无向量文本命中: resp=%+v err=%v", resp, err)
	}
}

func TestSearchPaginationBackfillAndTagsWithVector(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	mActive := uuid.MustParse("019b6fc0-0000-7000-8000-000000000001")
	qVec := pgvector.NewVector([]float32{1, 0, 0})

	// 1. 第一页 200 条均为已删除记录，第二页才出现 1 条 active 记录 -> 编排层必须翻页补齐，不返回假空
	deletedBatch := make([]uuid.UUID, 200)
	for i := range deletedBatch {
		deletedBatch[i] = uuid.Must(uuid.NewV7())
	}
	dbPage := newReadTestDB(t)
	evCalls := 0
	_ = dbPage.Callback().Query().After("gorm:query").Register("test:spage", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]uuid.UUID:
			if d.Statement.Table == "event" {
				evCalls++
				if evCalls == 1 {
					*dest = deletedBatch
				} else if evCalls == 2 {
					*dest = []uuid.UUID{mActive}
				}
			}
		case *[]memory.Memory:
			want := map[uuid.UUID]bool{}
			for _, v := range d.Statement.Vars {
				if id, ok := v.(uuid.UUID); ok {
					want[id] = true
				}
			}
			if want[mActive] {
				*dest = []memory.Memory{{ID: mActive, Kind: "event", Status: "active", Tier: "short", Importance: 0.8, SourceTrust: 1.0, CreatedAt: now}}
			}
		case *[]event.Event:
			*dest = []event.Event{{MemoryID: mActive, Content: "Postgres 调优"}}
		}
	})
	respPage, err := newTestSearchService(dbPage).Search(context.Background(), dto.SearchRequest{
		Query: "Postgres", Kinds: []string{"event"}, TopK: 10, VecWeight: 0.7, TextWeight: 0.3,
	}, now)
	if err != nil || len(respPage.Items) != 1 || respPage.Items[0].Memory.ID != mActive || evCalls < 2 {
		t.Fatalf("文本候选翻页补齐失败: resp=%+v calls=%d err=%v", respPage, evCalls, err)
	}

	// 2. 带 tags 且有后端查询向量时，即使标签知识与 query 无词面重合，也能靠向量在 tagged 集合中召回
	mTaggedVec := uuid.MustParse("019b6fc0-0000-7000-8000-000000000055")
	dbTags := newReadTestDB(t)
	_ = dbTags.Callback().Query().After("gorm:query").Register("test:stags", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]uuid.UUID:
			if d.Statement.Table == "knowledge" && !strings.Contains(d.Statement.SQL.String(), "ILIKE") {
				*dest = []uuid.UUID{mTaggedVec}
			}
		case *[]memory.Memory:
			if strings.Contains(d.Statement.SQL.String(), "embedding <=>") || strings.Contains(d.Statement.SQL.String(), "id IN") {
				*dest = []memory.Memory{{ID: mTaggedVec, Kind: "knowledge", Status: "active", Tier: "long", Importance: 0.9, SourceTrust: 1.0, Embedding: &qVec, CreatedAt: now}}
			}
		case *[]knowledge.Knowledge:
			*dest = []knowledge.Knowledge{{MemoryID: mTaggedVec, Title: "完全不重合标题", Description: "摘要", Tags: []string{"postgres"}}}
		}
	})
	respTags, err := newTestSearchService(dbTags).Search(context.Background(), dto.SearchRequest{
		Query:      "unrelated_keyword",
		Tags:       []string{"postgres"},
		TopK:       10,
		VecWeight:  0.7,
		TextWeight: 0.3,
	}, now)
	if err != nil || len(respTags.Items) != 1 || respTags.Items[0].Memory.ID != mTaggedVec {
		t.Fatalf("tags + query 必须支持在标签集内做向量召回: resp=%+v err=%v", respTags, err)
	}
}
