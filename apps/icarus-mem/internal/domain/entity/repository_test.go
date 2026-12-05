package entity

import (
	"context"
	"errors"
	"strings"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestEntityRepositoryBatchGuards(t *testing.T) {
	repo := NewEntityRepository(nil)
	if rows, err := repo.GetBatch(context.Background(), nil, nil); err != nil || rows == nil || len(rows) != 0 {
		t.Fatal("空批量查询必须返回空数组")
	}
	if !errors.Is(repo.DeleteBatch(context.Background(), nil, nil), gorm.ErrEmptySlice) {
		t.Fatal("必须拒绝空批量删除")
	}
}

func TestEntityRepositorySearchMemoryIDs(t *testing.T) {
	db, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=test"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var sql string
	_ = db.Callback().Query().After("gorm:query").Register("test:cap", func(d *gorm.DB) { sql = d.Statement.SQL.String() })
	svc := NewEntityService(NewEntityRepository(db))
	if _, err := svc.SearchMemoryIDs(context.Background(), nil, []string{"张三"}, 20); err != nil || !strings.Contains(sql, "ILIKE") {
		t.Fatalf("SearchMemoryIDs SQL 异常: %s (%v)", sql, err)
	}
}
