package knowledge

import (
	"context"
	"strings"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestKnowledgeRepositoryBatchGuards(t *testing.T) {
	items, err := NewKnowledgeRepository(nil).GetBatch(context.Background(), nil, nil)
	if err != nil || items == nil || len(items) != 0 {
		t.Fatalf("空 ID 应得到空数组: %v", err)
	}
	if err := NewKnowledgeRepository(nil).DeleteBatch(context.Background(), nil, nil); err == nil {
		t.Fatal("应拒绝空批量删除")
	}
}

func TestKnowledgeRepositorySearchMemoryIDs(t *testing.T) {
	db, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=test"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var sql string
	_ = db.Callback().Query().After("gorm:query").Register("test:cap", func(d *gorm.DB) { sql = d.Statement.SQL.String() })
	svc := NewKnowledgeService(NewKnowledgeRepository(db))
	if _, err := svc.SearchMemoryIDs(context.Background(), nil, []string{"架构"}, []string{"go"}, 20); err != nil || !strings.Contains(sql, "ILIKE") || !strings.Contains(sql, "tags &&") {
		t.Fatalf("SearchMemoryIDs SQL 异常: %s (%v)", sql, err)
	}
}
