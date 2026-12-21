package event

import (
	"context"
	"errors"
	"strings"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestEventRepositoryBatchGuards(t *testing.T) {
	repo := NewEventRepository(nil)
	if rows, err := repo.GetBatch(context.Background(), nil, nil); err != nil || rows == nil || len(rows) != 0 {
		t.Fatal("空批量查询必须返回空数组")
	}
	if !errors.Is(repo.DeleteBatch(context.Background(), nil, nil), gorm.ErrEmptySlice) {
		t.Fatal("必须拒绝空批量删除")
	}
}

func TestEventRepositorySearchMemoryIDs(t *testing.T) {
	db, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=test"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var sql string
	_ = db.Callback().Query().After("gorm:query").Register("test:cap", func(d *gorm.DB) { sql = d.Statement.SQL.String() })
	svc := NewEventService(NewEventRepository(db))
	if ids, err := svc.SearchMemoryIDs(context.Background(), nil, nil, 10); err != nil || len(ids) != 0 {
		t.Fatalf("空 tokens 期望空切片: %v %v", ids, err)
	}
	if _, err := svc.SearchMemoryIDs(context.Background(), nil, []string{"部署", "Postgres"}, 20); err != nil || !strings.Contains(sql, "ILIKE") {
		t.Fatalf("SearchMemoryIDs SQL 异常: %s (%v)", sql, err)
	}
}
