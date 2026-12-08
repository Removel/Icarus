package service

import (
	"context"
	"database/sql"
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

type deleteTestPool struct {
	gorm.ConnPool
	tx *deleteTestTx
}

func (p *deleteTestPool) BeginTx(context.Context, *sql.TxOptions) (gorm.ConnPool, error) {
	p.tx.begins++
	return p.tx, nil
}

type deleteTestTx struct {
	gorm.ConnPool
	begins, commits, rollbacks int
	commitErr                  error
	rollbackErr                error
}

func (tx *deleteTestTx) Commit() error   { tx.commits++; return tx.commitErr }
func (tx *deleteTestTx) Rollback() error { tx.rollbacks++; return tx.rollbackErr }

func newDeleteTestDB(t *testing.T) (*gorm.DB, *deleteTestTx) {
	t.Helper()
	db, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=unused"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	tx := &deleteTestTx{ConnPool: db.Statement.ConnPool}
	db.Statement.ConnPool = &deleteTestPool{ConnPool: db.Statement.ConnPool, tx: tx}
	return db, tx
}

func newTestMemoryDeleteService(db *gorm.DB, docStore docstore.DocumentStore) *MemoryDeleteService {
	return NewMemoryDeleteService(
		db,
		memory.NewMemoryService(memory.NewMemoryRepository(db)),
		event.NewEventService(event.NewEventRepository(db)),
		rule.NewRuleService(rule.NewRuleRepository(db)),
		entity.NewEntityService(entity.NewEntityRepository(db)),
		knowledge.NewKnowledgeService(knowledge.NewKnowledgeRepository(db)),
		link.NewLinkService(link.NewLinkRepository(db)),
		docStore,
		new(testGraphWriter), 5000000000)
}

func newTestChannelDeleteService(db *gorm.DB) *ChannelDeleteService {
	return NewChannelDeleteService(
		db,
		channel.NewChannelService(channel.NewChannelRepository(db)),
		link.NewLinkService(link.NewLinkRepository(db)),
		new(testGraphWriter), 5000000000)
}

func newTestLinkDeleteService(db *gorm.DB) *LinkDeleteService {
	return NewLinkDeleteService(db, link.NewLinkService(link.NewLinkRepository(db)), new(testGraphWriter), 5000000000)
}

type spyDeleteSession struct {
	docstore.DeleteSession
	commitErr   error
	rollbackErr error
	rollbacks   int
}

func (s *spyDeleteSession) Commit(ctx context.Context, paths []string) error {
	if s.commitErr != nil {
		return s.commitErr
	}
	return s.DeleteSession.Commit(ctx, paths)
}

func (s *spyDeleteSession) Rollback(ctx context.Context) error {
	s.rollbacks++
	if s.rollbackErr != nil {
		return s.rollbackErr
	}
	return s.DeleteSession.Rollback(ctx)
}

type spyDocStore struct {
	docstore.DocumentStore
	lastSession *spyDeleteSession
	commitErr   error
	rollbackErr error
	lockErr     error
}

func (s *spyDocStore) BeginDeleteSession(ctx context.Context) (docstore.DeleteSession, error) {
	if s.lockErr != nil {
		return nil, s.lockErr
	}
	inner, err := s.DocumentStore.BeginDeleteSession(ctx)
	if err != nil {
		return nil, err
	}
	wrapped := &spyDeleteSession{DeleteSession: inner, commitErr: s.commitErr, rollbackErr: s.rollbackErr}
	s.lastSession = wrapped
	return wrapped, nil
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
