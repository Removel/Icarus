package memory

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/pgvector/pgvector-go"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// 只检查关键 SQL，不连接数据库，也不新增测试数据库或驱动依赖。
func TestMemoryRepositorySQL(t *testing.T) {
	connection, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=test"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var sql string
	var vars []any
	capture := func(tx *gorm.DB) {
		sql = tx.Statement.SQL.String()
		vars = append([]any(nil), tx.Statement.Vars...)
	}
	if err := connection.Callback().Update().After("gorm:update").Register("test:capture", capture); err != nil {
		t.Fatal(err)
	}
	if err := connection.Callback().Query().After("gorm:query").Register("test:capture", capture); err != nil {
		t.Fatal(err)
	}
	repo := NewMemoryRepository(connection)
	ctx := context.Background()
	id := uuid.MustParse("01900000-0000-7000-8000-000000000001")

	// DryRun 不影响真实行数，因此允许返回 ErrRecordNotFound；断言的是生成的查询。
	err = repo.Update(ctx, nil, id, map[string]any{"importance": float32(0), "source_ref": nil})
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal(err)
	}
	if !strings.Contains(sql, `"importance"=$`) || !strings.Contains(sql, `"source_ref"=$`) ||
		len(vars) < 2 || vars[0] != float32(0) || vars[1] != nil {
		t.Fatalf("更新没有保留零值和 NULL: %s %v", sql, vars)
	}
	if err := repo.Update(ctx, nil, id, map[string]any{"kind": "rule"}); !errors.Is(err, gorm.ErrInvalidData) {
		t.Fatalf("应拒绝修改 kind，得到 %v", err)
	}

	_ = repo.Delete(ctx, nil, id)
	if !strings.HasPrefix(sql, `UPDATE "memory"`) || !strings.Contains(sql, `"status"=$`) || vars[0] != "deleted" {
		t.Fatalf("删除应更新管理状态，而非物理删除: %s %v", sql, vars)
	}

	_, err = repo.Get(ctx, nil, id)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sql, "status = $") || len(vars) < 2 || vars[1] != "active" {
		t.Fatalf("默认查询必须过滤 active: %s %v", sql, vars)
	}
}

func TestMemoryRepositoryHardDelete(t *testing.T) {
	tx, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=test"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var sql string
	if err := tx.Callback().Delete().After("gorm:delete").Register("test:capture", func(db *gorm.DB) {
		sql = db.Statement.SQL.String()
		db.RowsAffected = 1
	}); err != nil {
		t.Fatal(err)
	}
	repo := NewMemoryRepository(nil)
	id := uuid.MustParse("01900000-0000-7000-8000-000000000001")
	ctx := context.Background()
	if err := repo.HardDelete(ctx, tx, id); err != nil || !strings.HasPrefix(sql, `DELETE FROM "memory" WHERE id = $1`) {
		t.Fatalf("单条硬删除没有使用传入连接或 DELETE: %s, %v", sql, err)
	}
	if err := repo.HardDeleteBatch(ctx, tx, []uuid.UUID{id}); err != nil || !strings.HasPrefix(sql, `DELETE FROM "memory" WHERE id IN ($1)`) {
		t.Fatalf("批量硬删除不正确: %s, %v", sql, err)
	}
	if err := repo.HardDeleteBatch(ctx, tx, nil); !errors.Is(err, gorm.ErrEmptySlice) {
		t.Fatalf("必须拒绝空批量硬删除: %v", err)
	}
}

func TestMemoryRepositoryGetBatchActiveForShare(t *testing.T) {
	tx, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=test"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var sql string
	var vars []any
	if err := tx.Callback().Query().After("gorm:query").Register("test:capture", func(db *gorm.DB) {
		sql = db.Statement.SQL.String()
		vars = append([]any(nil), db.Statement.Vars...)
	}); err != nil {
		t.Fatal(err)
	}

	repo := NewMemoryRepository(nil)
	ctx := context.Background()

	if items, err := repo.GetBatchActiveForShare(ctx, tx, nil); err != nil || len(items) != 0 {
		t.Fatalf("空列表期望空切片: items=%v err=%v", items, err)
	}
	if _, err := repo.GetBatchActiveForShare(ctx, tx, []uuid.UUID{uuid.Nil}); !errors.Is(err, gorm.ErrInvalidData) {
		t.Fatalf("Nil UUID 必须拒绝: %v", err)
	}
	tooMany := make([]uuid.UUID, 101)
	for i := range tooMany {
		tooMany[i] = uuid.Must(uuid.NewV7())
	}
	if _, err := repo.GetBatchActiveForShare(ctx, tx, tooMany); !errors.Is(err, gorm.ErrInvalidData) {
		t.Fatalf("超过 100 条必须拒绝: %v", err)
	}

	id2 := uuid.MustParse("01900000-0000-7000-8000-000000000002")
	id1 := uuid.MustParse("01900000-0000-7000-8000-000000000001")
	if _, err := repo.GetBatchActiveForShare(ctx, tx, []uuid.UUID{id2, id1, id2}); err != nil {
		t.Fatalf("GetBatchActiveForShare 失败: %v", err)
	}
	if !strings.Contains(sql, "FOR SHARE") || !strings.Contains(sql, "status = $") || len(vars) < 3 || vars[0] != id1 || vars[1] != id2 {
		t.Fatalf("GetBatchActiveForShare 必须去重排序加锁并过滤 active: sql=%s vars=%v", sql, vars)
	}
}

func TestMemoryRepositoryGetBatchForUpdate(t *testing.T) {
	tx, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=test"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var sql string
	var vars []any
	if err := tx.Callback().Query().After("gorm:query").Register("test:capture", func(db *gorm.DB) {
		sql = db.Statement.SQL.String()
		vars = append([]any(nil), db.Statement.Vars...)
	}); err != nil {
		t.Fatal(err)
	}

	svc := NewMemoryService(NewMemoryRepository(tx))
	ctx := context.Background()

	if items, err := svc.GetBatchForUpdate(ctx, tx, nil); err != nil || len(items) != 0 {
		t.Fatalf("空列表期望空切片: items=%v err=%v", items, err)
	}
	if _, err := svc.GetBatchForUpdate(ctx, tx, []uuid.UUID{uuid.Nil}); !errors.Is(err, gorm.ErrInvalidData) {
		t.Fatalf("Nil UUID 必须拒绝: %v", err)
	}
	tooMany := make([]uuid.UUID, 101)
	for i := range tooMany {
		tooMany[i] = uuid.Must(uuid.NewV7())
	}
	if _, err := svc.GetBatchForUpdate(ctx, tx, tooMany); !errors.Is(err, gorm.ErrInvalidData) {
		t.Fatalf("超过 100 条必须拒绝: %v", err)
	}

	id2 := uuid.MustParse("01900000-0000-7000-8000-000000000002")
	id1 := uuid.MustParse("01900000-0000-7000-8000-000000000001")
	if _, err := svc.GetBatchForUpdate(ctx, tx, []uuid.UUID{id2, id1, id2}); err != nil {
		t.Fatalf("GetBatchForUpdate 失败: %v", err)
	}
	if !strings.Contains(sql, "FOR UPDATE") || !strings.Contains(sql, "ORDER BY id ASC") || strings.Contains(sql, "status") || len(vars) != 2 || vars[0] != id1 || vars[1] != id2 {
		t.Fatalf("GetBatchForUpdate 必须去重排序加 FOR UPDATE 且不过滤 status: sql=%s vars=%v", sql, vars)
	}

	sql = ""
	if _, err := svc.GetBatchForUpdate(ctx, nil, []uuid.UUID{id2, id1}); err != nil {
		t.Fatalf("无锁预读 GetBatchForUpdate 失败: %v", err)
	}
	if strings.Contains(sql, "FOR UPDATE") || strings.Contains(sql, "status") {
		t.Fatalf("tx=nil 时不应加 FOR UPDATE 或过滤 status: sql=%s", sql)
	}
}

func TestMemoryRepositoryFindDecayCandidatesForUpdate(t *testing.T) {
	tx, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=test"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var sql string
	var vars []any
	if err := tx.Callback().Query().After("gorm:query").Register("test:capture", func(db *gorm.DB) {
		sql = db.Statement.SQL.String()
		vars = append([]any(nil), db.Statement.Vars...)
	}); err != nil {
		t.Fatal(err)
	}

	svc := NewMemoryService(NewMemoryRepository(tx))
	ctx := context.Background()

	if _, err := svc.FindDecayCandidatesForUpdate(ctx, tx, []uuid.UUID{uuid.Nil}, 10); !errors.Is(err, gorm.ErrInvalidData) {
		t.Fatalf("Nil UUID 必须拒绝: %v", err)
	}
	tooMany := make([]uuid.UUID, 101)
	for i := range tooMany {
		tooMany[i] = uuid.Must(uuid.NewV7())
	}
	if _, err := svc.FindDecayCandidatesForUpdate(ctx, tx, tooMany, 10); !errors.Is(err, gorm.ErrInvalidData) {
		t.Fatalf("超过 100 条必须拒绝: %v", err)
	}
	for _, badLimit := range []int{0, -1, 101} {
		if _, err := svc.FindDecayCandidatesForUpdate(ctx, tx, nil, badLimit); !errors.Is(err, gorm.ErrInvalidData) {
			t.Fatalf("扫描 limit=%d 必须拒绝: %v", badLimit, err)
		}
	}

	id2 := uuid.MustParse("01900000-0000-7000-8000-000000000002")
	id1 := uuid.MustParse("01900000-0000-7000-8000-000000000001")
	if _, err := svc.FindDecayCandidatesForUpdate(ctx, tx, []uuid.UUID{id2, id1, id2}, 0); err != nil {
		t.Fatalf("指定 ids 查询失败: %v", err)
	}
	if !strings.Contains(sql, "status = $") || !strings.Contains(sql, "decay_days IS NOT NULL") ||
		!strings.Contains(sql, "ORDER BY id ASC") || !strings.Contains(sql, "FOR UPDATE") ||
		strings.Contains(sql, "SKIP LOCKED") || len(vars) != 3 || vars[0] != "active" || vars[1] != id1 || vars[2] != id2 {
		t.Fatalf("指定 ids SQL 异常: sql=%s vars=%v", sql, vars)
	}

	sql = ""
	if _, err := svc.FindDecayCandidatesForUpdate(ctx, tx, nil, 50); err != nil {
		t.Fatalf("扫描模式查询失败: %v", err)
	}
	if !strings.Contains(sql, "status = $") || !strings.Contains(sql, "decay_days IS NOT NULL") ||
		!strings.Contains(sql, "COALESCE(last_used_at, created_at) ASC") ||
		!strings.Contains(sql, "LIMIT $") || len(vars) != 2 || vars[0] != "active" || vars[1] != 50 ||
		!strings.Contains(sql, "FOR UPDATE SKIP LOCKED") {
		t.Fatalf("扫描模式 SQL 异常: sql=%s vars=%v", sql, vars)
	}
}

func TestMemoryRepositoryGetBatchByStatusesAndSearchCandidates(t *testing.T) {
	tx, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=test"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var sql string
	var vars []any
	if err := tx.Callback().Query().After("gorm:query").Register("test:capture", func(db *gorm.DB) {
		sql = db.Statement.SQL.String()
		vars = append([]any(nil), db.Statement.Vars...)
	}); err != nil {
		t.Fatal(err)
	}

	svc := NewMemoryService(NewMemoryRepository(tx))
	ctx := context.Background()
	id1 := uuid.MustParse("01900000-0000-7000-8000-000000000001")

	if items, err := svc.GetBatchByStatuses(ctx, nil, nil, []string{"active"}); err != nil || len(items) != 0 {
		t.Fatalf("空列表期望空切片: %v %v", items, err)
	}
	if _, err := svc.GetBatchByStatuses(ctx, nil, []uuid.UUID{id1}, []string{"bad"}); !errors.Is(err, gorm.ErrInvalidData) {
		t.Fatalf("非法 status 必须拒绝: %v", err)
	}
	if _, err := svc.GetBatchByStatuses(ctx, nil, []uuid.UUID{id1}, []string{"active", "archived"}); err != nil {
		t.Fatalf("GetBatchByStatuses 失败: %v", err)
	}
	if !strings.Contains(sql, "id IN") || !strings.Contains(sql, "status IN") || strings.Contains(sql, "FOR UPDATE") {
		t.Fatalf("GetBatchByStatuses SQL 异常: sql=%s vars=%v", sql, vars)
	}

	sql = ""
	vec := pgvector.NewVector([]float32{0.1, 0.2, 0.3})
	if _, err := svc.SearchCandidates(ctx, nil, CandidateFilter{
		Kinds:          []string{"event", "rule"},
		Tiers:          []string{"short", "mid"},
		Statuses:       []string{"active"},
		QueryEmbedding: &vec,
		OrderByVector:  true,
		Limit:          50,
	}); err != nil {
		t.Fatalf("SearchCandidates 失败: %v", err)
	}
	if !strings.Contains(sql, "status IN") || !strings.Contains(sql, "kind IN") || !strings.Contains(sql, "tier IN") ||
		!strings.Contains(sql, "vector_dims(embedding)") || !strings.Contains(sql, "embedding <=>") {
		t.Fatalf("SearchCandidates SQL 异常: sql=%s vars=%v", sql, vars)
	}
}

func TestGetBatchAnyStatus(t *testing.T) {
	db, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=test"), &gorm.Config{DryRun: true, DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	var query string
	db.Callback().Query().After("gorm:query").Register("test:graph_read", func(tx *gorm.DB) { query = tx.Statement.SQL.String() })
	svc := NewMemoryService(NewMemoryRepository(db))
	if _, err := svc.GetBatchAnyStatus(context.Background(), nil, []uuid.UUID{uuid.Must(uuid.NewV7())}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(query, "id IN") || strings.Contains(query, "status") || strings.Contains(query, "FOR UPDATE") {
		t.Fatalf("图读回不得过滤状态或加锁: %s", query)
	}
	query = ""
	if rows, err := svc.GetBatchAnyStatus(context.Background(), nil, nil); err != nil || len(rows) != 0 || query != "" {
		t.Fatalf("空集合不得扫描: %v %v %s", rows, err, query)
	}
}
