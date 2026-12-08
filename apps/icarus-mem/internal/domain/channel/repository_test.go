package channel

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestChannelRepositoryExplicitTx(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tx, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 user=unused dbname=unused sslmode=disable"), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	repo := NewChannelRepository(nil)
	query, err := repo.query(ctx, tx)
	if err != nil || query.Statement.ConnPool != tx.Statement.ConnPool || query.Statement.Context != ctx {
		t.Fatalf("没有使用调用方事务和上下文: %v", err)
	}
	if err := repo.DeleteBatch(ctx, tx, nil); err == nil {
		t.Fatal("应拒绝空批量删除")
	}
}

func TestChannelRepositoryHardDelete(t *testing.T) {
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
	repo := NewChannelRepository(nil)
	id := uuid.MustParse("01900000-0000-7000-8000-000000000001")
	ctx := context.Background()
	if err := repo.HardDelete(ctx, tx, id); err != nil || !strings.HasPrefix(sql, `DELETE FROM "channel" WHERE id = $1`) {
		t.Fatalf("单条硬删除没有使用传入连接或 DELETE: %s, %v", sql, err)
	}
	if err := repo.HardDeleteBatch(ctx, tx, []uuid.UUID{id}); err != nil || !strings.HasPrefix(sql, `DELETE FROM "channel" WHERE id IN ($1)`) {
		t.Fatalf("批量硬删除不正确: %s, %v", sql, err)
	}
	if err := repo.HardDeleteBatch(ctx, tx, nil); !errors.Is(err, gorm.ErrEmptySlice) {
		t.Fatalf("必须拒绝空批量硬删除: %v", err)
	}
}

func TestChannelRepositoryFindActiveAndForShare(t *testing.T) {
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

	repo := NewChannelRepository(nil)
	ctx := context.Background()

	// 空输入必须安全返回空切片
	if items, err := repo.FindActiveByNames(ctx, tx, nil); err != nil || len(items) != 0 {
		t.Fatalf("FindActiveByNames 空列表期望空切片: items=%v err=%v", items, err)
	}
	if _, err := repo.FindActiveByNames(ctx, tx, []string{"work", "work", "personal"}); err != nil {
		t.Fatalf("FindActiveByNames 失败: %v", err)
	}
	if !strings.Contains(sql, "name IN") || !strings.Contains(sql, "status = $") {
		t.Fatalf("FindActiveByNames SQL 异常: %s %v", sql, vars)
	}

	if items, err := repo.GetBatchActiveForShare(ctx, tx, nil); err != nil || len(items) != 0 {
		t.Fatalf("GetBatchActiveForShare 空列表期望空切片: items=%v err=%v", items, err)
	}
	id2 := uuid.MustParse("01900000-0000-7000-8000-000000000002")
	id1 := uuid.MustParse("01900000-0000-7000-8000-000000000001")
	if _, err := repo.GetBatchActiveForShare(ctx, tx, []uuid.UUID{id2, id1}); err != nil {
		t.Fatalf("GetBatchActiveForShare 失败: %v", err)
	}
	if !strings.Contains(sql, "FOR SHARE") || !strings.Contains(sql, "status = $") || len(vars) < 3 || vars[0] != id1 || vars[1] != id2 {
		t.Fatalf("GetBatchActiveForShare 必须排序加锁并过滤 active: sql=%s vars=%v", sql, vars)
	}
}

func TestChannelRepositoryGetBatchForUpdate(t *testing.T) {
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

	svc := NewChannelService(NewChannelRepository(tx))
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
}

func TestGetBatchAnyStatus(t *testing.T) {
	db, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=test"), &gorm.Config{DryRun: true, DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	var query string
	db.Callback().Query().After("gorm:query").Register("test:graph_read", func(tx *gorm.DB) { query = tx.Statement.SQL.String() })
	svc := NewChannelService(NewChannelRepository(db))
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
