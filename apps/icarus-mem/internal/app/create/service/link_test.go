package service

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

func newLinkTestService(db *gorm.DB) *LinkCreateService {
	return NewLinkCreateService(
		db,
		memory.NewMemoryService(memory.NewMemoryRepository(nil)),
		channel.NewChannelService(channel.NewChannelRepository(nil)),
		link.NewLinkService(link.NewLinkRepository(nil)),
		new(testGraphWriter), 5000000000)
}

func TestLinkCreateServiceWritesAndLockOrdering(t *testing.T) {
	memID := uuid.MustParse("01900000-0000-7000-8000-000000000011")
	chID := uuid.MustParse("01900000-0000-7000-8000-000000000012")

	for _, batch := range []bool{false, true} {
		db, tx := createTestDB(t)
		svc := newLinkTestService(db)

		var queryTables []string
		if err := db.Callback().Query().After("gorm:query").Register("test:link_queries", func(db *gorm.DB) {
			if tx.commits > 0 {
				if db.Statement.ConnPool == tx {
					t.Fatal("写后读取不得复用已提交事务")
				}
				return
			}
			if db.Statement.ConnPool != tx {
				t.Fatal("事务内查询必须复用同一事务")
			}
			queryTables = append(queryTables, db.Statement.Table)
			switch dest := db.Statement.Dest.(type) {
			case *[]memory.Memory:
				*dest = []memory.Memory{{ID: memID, Status: "active"}}
			case *[]channel.Channel:
				*dest = []channel.Channel{{ID: chID, Status: "active"}}
			}
		}); err != nil {
			t.Fatal(err)
		}

		req := dto.LinkCreateRequest{
			FromKind: "memory", FromRef: memID.String(),
			ToKind: "channel", ToRef: chID.String(),
			Category: "membership", Description: "归属", Source: "conversation",
		}
		if !batch {
			res, err := svc.CreateLink(context.Background(), req)
			if err != nil {
				t.Fatalf("CreateLink 失败: %v", err)
			}
			if res.Link.ID.Version() != 7 || res.Link.Status != "active" {
				t.Fatalf("响应异常: %+v", res)
			}
		} else {
			req2 := req
			req2.Category = "related"
			items, err := svc.CreateLinkBatch(context.Background(), []dto.LinkCreateRequest{req, req2})
			if err != nil {
				t.Fatalf("CreateLinkBatch 失败: %v", err)
			}
			if len(items) != 2 || items[0].Link.ID == items[1].Link.ID {
				t.Fatalf("批量响应异常: %+v", items)
			}
		}

		if len(queryTables) != 3 || queryTables[0] != "memory" || queryTables[1] != "channel" || queryTables[2] != "link" {
			t.Fatalf("必须严格按 memory -> channel -> link 顺序加锁与查重，实际: %v", queryTables)
		}
		if tx.begins != 1 || tx.commits != 1 || tx.rollbacks != 0 {
			t.Fatalf("事务状态异常: %+v", tx)
		}
	}
}

func TestLinkCreateServiceChunkedOver100Endpoints(t *testing.T) {
	db, tx := createTestDB(t)
	svc := newLinkTestService(db)

	// 100 条 memory -> memory 关系涉及 200 个不重复 memory ID，必须分 2 批调 GetBatchActiveForShare
	requests := make([]dto.LinkCreateRequest, 100)
	allMem := make(map[uuid.UUID]bool, 200)
	for i := 0; i < 100; i++ {
		a := uuid.Must(uuid.NewV7())
		b := uuid.Must(uuid.NewV7())
		allMem[a] = true
		allMem[b] = true
		requests[i] = dto.LinkCreateRequest{
			FromKind: "memory", FromRef: a.String(),
			ToKind: "memory", ToRef: b.String(),
			Category: "related", Description: "关联", Source: "test",
		}
	}

	memQueryCalls := 0
	if err := db.Callback().Query().After("gorm:query").Register("test:chunk_mem", func(db *gorm.DB) {
		if dest, ok := db.Statement.Dest.(*[]memory.Memory); ok {
			memQueryCalls++
			// 从 SQL 参数提取本次查询的所有 UUID 并返回活跃对象
			for _, v := range db.Statement.Vars {
				if id, ok := v.(uuid.UUID); ok && allMem[id] {
					*dest = append(*dest, memory.Memory{ID: id, Status: "active"})
				}
			}
		}
	}); err != nil {
		t.Fatal(err)
	}

	items, err := svc.CreateLinkBatch(context.Background(), requests)
	if err != nil {
		t.Fatalf("百条超百端点批量建边失败: %v", err)
	}
	if len(items) != 100 || memQueryCalls != 2 || tx.commits != 1 {
		t.Fatalf("期望 2 次 memory 分片查询与 100 条写入: len=%d memCalls=%d tx=%+v", len(items), memQueryCalls, tx)
	}
}

func TestLinkCreateServiceMissingEndpointsAndDuplicates(t *testing.T) {
	mem1 := uuid.MustParse("01900000-0000-7000-8000-000000000021")
	mem2 := uuid.MustParse("01900000-0000-7000-8000-000000000022")
	ch1 := uuid.MustParse("01900000-0000-7000-8000-000000000023")

	// 1. 批内重复五元组（不开事务直接拒绝 -> 100005）
	db, tx := createTestDB(t)
	svc := newLinkTestService(db)
	dupReq := dto.LinkCreateRequest{
		FromKind: "memory", FromRef: mem1.String(),
		ToKind: "channel", ToRef: ch1.String(),
		Category: "membership", Description: "d", Source: "s",
	}
	_, err := svc.CreateLinkBatch(context.Background(), []dto.LinkCreateRequest{dupReq, dupReq})
	code, _, details, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
	failure, ok := details.(*dto.CreateError)
	if code != apperr.CodeResourceConflict || !ok || failure.Issues[0].Path != "items[1]" || tx.begins != 0 {
		t.Fatalf("批内重边期望 100005 且不开事务: code=%d details=%#v tx=%+v err=%v", code, details, tx, err)
	}

	// 2. 缺失 memory 端点 -> 200001
	db, tx = createTestDB(t)
	svc = newLinkTestService(db)
	if err := db.Callback().Query().After("gorm:query").Register("test:missing_mem", func(db *gorm.DB) {
		if dest, ok := db.Statement.Dest.(*[]channel.Channel); ok {
			*dest = []channel.Channel{{ID: ch1, Status: "active"}}
		}
	}); err != nil {
		t.Fatal(err)
	}
	_, err = svc.CreateLink(context.Background(), dupReq)
	code, _, details, _ = apperr.Resolve(err, apperr.CodeResourceNotFound)
	failure, ok = details.(*dto.CreateError)
	if code != apperr.CodeMemoryNotFound || !ok || failure.Issues[0].Path != "from_ref" || tx.rollbacks != 1 {
		t.Fatalf("缺失 memory 期望 200001: code=%d details=%#v tx=%+v err=%v", code, details, tx, err)
	}

	// 3. 缺失 channel 端点 -> 100004
	db, tx = createTestDB(t)
	svc = newLinkTestService(db)
	if err := db.Callback().Query().After("gorm:query").Register("test:missing_ch", func(db *gorm.DB) {
		if dest, ok := db.Statement.Dest.(*[]memory.Memory); ok {
			*dest = []memory.Memory{{ID: mem1, Status: "active"}}
		}
	}); err != nil {
		t.Fatal(err)
	}
	_, err = svc.CreateLink(context.Background(), dupReq)
	code, _, details, _ = apperr.Resolve(err, apperr.CodeResourceNotFound)
	failure, ok = details.(*dto.CreateError)
	if code != apperr.CodeResourceNotFound || !ok || failure.Issues[0].Path != "to_ref" || tx.rollbacks != 1 {
		t.Fatalf("缺失 channel 期望 100004: code=%d details=%#v tx=%+v err=%v", code, details, tx, err)
	}

	// 4. 事务内活跃重复边 -> 100005
	db, tx = createTestDB(t)
	svc = newLinkTestService(db)
	if err := db.Callback().Query().After("gorm:query").Register("test:dup_db_link", func(db *gorm.DB) {
		switch dest := db.Statement.Dest.(type) {
		case *[]memory.Memory:
			*dest = []memory.Memory{{ID: mem1, Status: "active"}, {ID: mem2, Status: "active"}}
		case *[]channel.Channel:
			*dest = []channel.Channel{{ID: ch1, Status: "active"}}
		case *[]link.Link:
			*dest = []link.Link{{
				ID: uuid.Must(uuid.NewV7()), FromKind: "memory", FromRef: mem1,
				ToKind: "channel", ToRef: ch1, Category: "membership", Status: "active",
			}}
		}
	}); err != nil {
		t.Fatal(err)
	}
	_, err = svc.CreateLink(context.Background(), dupReq)
	code, _, details, _ = apperr.Resolve(err, apperr.CodeResourceNotFound)
	failure, ok = details.(*dto.CreateError)
	if code != apperr.CodeResourceConflict || !ok || failure.Stage != "validate" || tx.rollbacks != 1 {
		t.Fatalf("库内活跃重边期望 100005: code=%d details=%#v tx=%+v err=%v", code, details, tx, err)
	}

	// 5. DB 唯一约束兜底 -> 100005
	db, tx = createTestDB(t)
	svc = newLinkTestService(db)
	if err := db.Callback().Query().After("gorm:query").Register("test:endpoints_ok", func(db *gorm.DB) {
		switch dest := db.Statement.Dest.(type) {
		case *[]memory.Memory:
			*dest = []memory.Memory{{ID: mem1, Status: "active"}}
		case *[]channel.Channel:
			*dest = []channel.Channel{{ID: ch1, Status: "active"}}
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Create().Before("gorm:create").Register("test:link_unique_err", func(db *gorm.DB) {
		if strings.Contains(db.Statement.Table, "link") {
			_ = db.AddError(gorm.ErrDuplicatedKey)
		}
	}); err != nil {
		t.Fatal(err)
	}
	_, err = svc.CreateLink(context.Background(), dupReq)
	code, _, _, _ = apperr.Resolve(err, apperr.CodeResourceNotFound)
	if code != apperr.CodeResourceConflict || tx.rollbacks != 1 {
		t.Fatalf("DB 唯一约束冲突期望 100005: code=%d tx=%+v err=%v", code, tx, err)
	}

	// 6. 真实 PostgreSQL 23505 驱动错误兜底 -> 100005
	db, tx = createTestDB(t)
	svc = newLinkTestService(db)
	if err := db.Callback().Query().After("gorm:query").Register("test:endpoints_ok_2", func(db *gorm.DB) {
		switch dest := db.Statement.Dest.(type) {
		case *[]memory.Memory:
			*dest = []memory.Memory{{ID: mem1, Status: "active"}}
		case *[]channel.Channel:
			*dest = []channel.Channel{{ID: ch1, Status: "active"}}
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Create().Before("gorm:create").Register("test:link_pg_23505", func(db *gorm.DB) {
		if strings.Contains(db.Statement.Table, "link") {
			_ = db.AddError(&pgconn.PgError{Code: "23505", Message: "duplicate key value violates unique constraint"})
		}
	}); err != nil {
		t.Fatal(err)
	}
	_, err = svc.CreateLink(context.Background(), dupReq)
	code, _, details, _ = apperr.Resolve(err, apperr.CodeResourceNotFound)
	failure, ok = details.(*dto.CreateError)
	if code != apperr.CodeResourceConflict || !ok || failure.Outcome != "rolled_back" || tx.rollbacks != 1 {
		t.Fatalf("PostgreSQL 23505 唯一约束冲突期望 100005: code=%d details=%#v tx=%+v err=%v", code, details, tx, err)
	}
}
