package service

import (
	"context"
	"database/sql"
	"io"
	"testing"

	"github.com/FalkorDB/falkordb-go/v2"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/entity"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/rule"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/docstore"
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

type updateTestPool struct {
	gorm.ConnPool
	tx *updateTestTx
}

func (p *updateTestPool) BeginTx(context.Context, *sql.TxOptions) (gorm.ConnPool, error) {
	p.tx.begins++
	return p.tx, nil
}

type updateTestTx struct {
	gorm.ConnPool
	begins, commits, rollbacks int
	commitErr                  error
	rollbackErr                error
}

func (tx *updateTestTx) Commit() error   { tx.commits++; return tx.commitErr }
func (tx *updateTestTx) Rollback() error { tx.rollbacks++; return tx.rollbackErr }

func newUpdateTestDB(t *testing.T) (*gorm.DB, *updateTestTx) {
	t.Helper()
	db, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=unused"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	tx := &updateTestTx{ConnPool: db.Statement.ConnPool}
	db.Statement.ConnPool = &updateTestPool{ConnPool: db.Statement.ConnPool, tx: tx}
	return db, tx
}

func newTestMemoryUpdateService(db *gorm.DB) *MemoryUpdateService {
	return NewMemoryUpdateService(
		db,
		memory.NewMemoryService(memory.NewMemoryRepository(db)),
		event.NewEventService(event.NewEventRepository(db)),
		rule.NewRuleService(rule.NewRuleRepository(db)),
		entity.NewEntityService(entity.NewEntityRepository(db)),
		new(testGraphWriter), 5000000000, testEmbedder{})
}

func newTestKnowledgeUpdateService(db *gorm.DB, docStore docstore.DocumentStore) *KnowledgeUpdateService {
	return NewKnowledgeUpdateService(
		db,
		memory.NewMemoryService(memory.NewMemoryRepository(db)),
		knowledge.NewKnowledgeService(knowledge.NewKnowledgeRepository(db)),
		docStore,
		new(testGraphWriter), 5000000000, testEmbedder{})
}

func newTestChannelUpdateService(db *gorm.DB) *ChannelUpdateService {
	return NewChannelUpdateService(db, channel.NewChannelService(channel.NewChannelRepository(db)), new(testGraphWriter), 5000000000)
}

func newTestLinkUpdateService(db *gorm.DB) *LinkUpdateService {
	return NewLinkUpdateService(
		db,
		memory.NewMemoryService(memory.NewMemoryRepository(db)),
		channel.NewChannelService(channel.NewChannelRepository(db)),
		link.NewLinkService(link.NewLinkRepository(db)),
		new(testGraphWriter), 5000000000)
}

func newTestLifecycleService(db *gorm.DB) *LifecycleService {
	return NewLifecycleService(db, memory.NewMemoryService(memory.NewMemoryRepository(db)), DefaultLifecyclePolicy(), new(testGraphWriter), 5000000000)
}

type spyReplaceSession struct {
	docstore.ReplaceSession
	commitErr   error
	rollbackErr error
	rollbacks   int
}

func (s *spyReplaceSession) Commit(ctx context.Context, targetRel string, staged *docstore.StagedDocument) (docstore.SavedDocument, error) {
	if s.commitErr != nil {
		return docstore.SavedDocument{}, s.commitErr
	}
	return s.ReplaceSession.Commit(ctx, targetRel, staged)
}

func (s *spyReplaceSession) Rollback(ctx context.Context) error {
	s.rollbacks++
	if s.rollbackErr != nil {
		return s.rollbackErr
	}
	return s.ReplaceSession.Rollback(ctx)
}

type spyReplaceDocStore struct {
	docstore.DocumentStore
	lastSession *spyReplaceSession
	commitErr   error
	rollbackErr error
}

func (s *spyReplaceDocStore) BeginReplaceSession(ctx context.Context) (docstore.ReplaceSession, error) {
	inner, err := s.DocumentStore.BeginReplaceSession(ctx)
	if err != nil {
		return nil, err
	}
	wrapped := &spyReplaceSession{ReplaceSession: inner, commitErr: s.commitErr, rollbackErr: s.rollbackErr}
	s.lastSession = wrapped
	return wrapped, nil
}

type uploadedDocReader struct {
	Filename string
	Content  io.Reader
}

type testGraphWriter struct {
	calls int
	err   error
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
