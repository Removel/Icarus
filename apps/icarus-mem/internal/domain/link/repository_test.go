package link

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestLinkRepositoryBatchGuards(t *testing.T) {
	if err := NewLinkRepository(nil).UpdateBatch(context.Background(), nil, nil); err == nil {
		t.Fatal("应拒绝空批量更新")
	}
}

func TestLinkRepositoryHardDelete(t *testing.T) {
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
	repo := NewLinkRepository(nil)
	id := uuid.MustParse("01900000-0000-7000-8000-000000000001")
	ctx := context.Background()
	if err := repo.HardDelete(ctx, tx, id); err != nil || !strings.HasPrefix(sql, `DELETE FROM "link" WHERE id = $1`) {
		t.Fatalf("单条硬删除没有使用传入连接或 DELETE: %s, %v", sql, err)
	}
	if err := repo.HardDeleteBatch(ctx, tx, []uuid.UUID{id}); err != nil || !strings.HasPrefix(sql, `DELETE FROM "link" WHERE id IN ($1)`) {
		t.Fatalf("批量硬删除不正确: %s, %v", sql, err)
	}
	if err := repo.HardDeleteBatch(ctx, tx, nil); !errors.Is(err, gorm.ErrEmptySlice) {
		t.Fatalf("必须拒绝空批量硬删除: %v", err)
	}
}

func TestLinkRepositoryFindActiveDuplicates(t *testing.T) {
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

	repo := NewLinkRepository(nil)
	ctx := context.Background()

	if items, err := repo.FindActiveDuplicates(ctx, tx, nil); err != nil || len(items) != 0 {
		t.Fatalf("空列表期望空切片: items=%v err=%v", items, err)
	}
	if _, err := repo.FindActiveDuplicates(ctx, tx, []LinkKey{{FromKind: "bad"}}); !errors.Is(err, gorm.ErrInvalidData) {
		t.Fatalf("非法 LinkKey 必须拒绝: %v", err)
	}
	tooMany := make([]LinkKey, 101)
	id1 := uuid.MustParse("01900000-0000-7000-8000-000000000001")
	id2 := uuid.MustParse("01900000-0000-7000-8000-000000000002")
	for i := range tooMany {
		tooMany[i] = LinkKey{FromKind: "memory", FromRef: id1, ToKind: "channel", ToRef: id2, Category: "membership"}
	}
	if _, err := repo.FindActiveDuplicates(ctx, tx, tooMany); !errors.Is(err, gorm.ErrInvalidData) {
		t.Fatalf("超过 100 条必须拒绝: %v", err)
	}

	keys := []LinkKey{
		{FromKind: "memory", FromRef: id1, ToKind: "channel", ToRef: id2, Category: "membership"},
		{FromKind: "memory", FromRef: id2, ToKind: "memory", ToRef: id1, Category: "related"},
	}
	if _, err := repo.FindActiveDuplicates(ctx, tx, keys); err != nil {
		t.Fatalf("FindActiveDuplicates 失败: %v", err)
	}
	if !strings.Contains(sql, "status = $") || !strings.Contains(sql, "from_kind = $") || len(vars) != 11 {
		t.Fatalf("FindActiveDuplicates SQL 异常: sql=%s vars=%v", sql, vars)
	}
}
