package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/pgvector/pgvector-go"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/read/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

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
