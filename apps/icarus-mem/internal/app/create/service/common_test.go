package service

import (
	"context"
	"database/sql"
	"testing"

	"github.com/FalkorDB/falkordb-go/v2"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type testEmbedder struct{}

func (testEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	result := make([][]float32, len(texts))
	for i := range texts {
		result[i] = []float32{1, 2, 3}
	}
	return result, nil
}

type embedFunc func(context.Context, []string) ([][]float32, error)

func (f embedFunc) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	return f(ctx, texts)
}

type testGraphWriter struct {
	err   error
	calls int
	exec  func(string, map[string]any)
}

func (g *testGraphWriter) Exec(_ context.Context, q string, p map[string]any) (*falkordb.QueryResult, error) {
	g.calls++
	if g.exec != nil {
		g.exec(q, p)
	}
	if g.err != nil {
		return nil, g.err
	}
	return falkordb.QueryResultNew(&falkordb.Graph{}, []any{
		[]any{[]any{int64(falkordb.COLUMN_SCALAR), "props"}},
		[]any{[]any{[]any{
			int64(falkordb.VALUE_MAP),
			[]any{"id", []any{int64(falkordb.VALUE_STRING), "id"}},
		}}},
		[]any{"Nodes deleted: 1", "Relationships deleted: 1"},
	})
}

// DryRun 保留真实 GORM SQL 构建和 domain 调用，只替代事务连接，不访问外部库。
type createTestPool struct {
	gorm.ConnPool
	tx *createTestTransaction
}

func (p *createTestPool) BeginTx(context.Context, *sql.TxOptions) (gorm.ConnPool, error) {
	p.tx.begins++
	return p.tx, nil
}

type createTestTransaction struct {
	gorm.ConnPool
	begins, commits, rollbacks int
	commitError                error
}

func (tx *createTestTransaction) Commit() error   { tx.commits++; return tx.commitError }
func (tx *createTestTransaction) Rollback() error { tx.rollbacks++; return nil }

func createTestDB(t *testing.T) (*gorm.DB, *createTestTransaction) {
	t.Helper()
	db, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=unused"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	tx := &createTestTransaction{ConnPool: db.Statement.ConnPool}
	db.Statement.ConnPool = &createTestPool{ConnPool: db.Statement.ConnPool, tx: tx}
	return db, tx
}
