package channel

import (
	"context"
	"testing"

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
