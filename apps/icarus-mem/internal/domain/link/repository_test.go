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
