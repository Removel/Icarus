package handler

import (
	"context"
	"database/sql"
	"testing"

	"github.com/FalkorDB/falkordb-go/v2"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/delete/service"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/entity"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/rule"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/docstore"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

type handlerTestPool struct {
	gorm.ConnPool
	tx *handlerTestTx
}

func (p *handlerTestPool) BeginTx(context.Context, *sql.TxOptions) (gorm.ConnPool, error) {
	return p.tx, nil
}

type handlerTestTx struct {
	gorm.ConnPool
}

func (*handlerTestTx) Commit() error   { return nil }
func (*handlerTestTx) Rollback() error { return nil }

func newHandlerTestRouter(t *testing.T, db *gorm.DB, docStore docstore.DocumentStore) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(response.RecoveryMiddleware(), response.ErrorMiddleware())
	app := r.Group("/api/app")
	memSvc := service.NewMemoryDeleteService(
		db,
		memory.NewMemoryService(memory.NewMemoryRepository(db)),
		event.NewEventService(event.NewEventRepository(db)),
		rule.NewRuleService(rule.NewRuleRepository(db)),
		entity.NewEntityService(entity.NewEntityRepository(db)),
		knowledge.NewKnowledgeService(knowledge.NewKnowledgeRepository(db)),
		link.NewLinkService(link.NewLinkRepository(db)),
		docStore,
		new(testGraphWriter), 5000000000)
	chSvc := service.NewChannelDeleteService(
		db,
		channel.NewChannelService(channel.NewChannelRepository(db)),
		link.NewLinkService(link.NewLinkRepository(db)),
		new(testGraphWriter), 5000000000)
	lnkSvc := service.NewLinkDeleteService(db, link.NewLinkService(link.NewLinkRepository(db)), new(testGraphWriter), 5000000000)

	NewMemoryDeleteHandler(memSvc).RegisterRoutes(app)
	NewChannelDeleteHandler(chSvc).RegisterRoutes(app)
	NewLinkDeleteHandler(lnkSvc).RegisterRoutes(app)
	return r
}

func newHandlerTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=unused"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	db.Statement.ConnPool = &handlerTestPool{ConnPool: db.Statement.ConnPool, tx: &handlerTestTx{ConnPool: db.Statement.ConnPool}}
	return db
}

type testGraphWriter struct{}

func (*testGraphWriter) Exec(context.Context, string, map[string]any) (*falkordb.QueryResult, error) {
	return falkordb.QueryResultNew(&falkordb.Graph{}, []any{
		[]any{[]any{int64(falkordb.COLUMN_SCALAR), "props"}},
		[]any{[]any{[]any{
			int64(falkordb.VALUE_MAP),
			[]any{"id", []any{int64(falkordb.VALUE_STRING), "id"}},
		}}},
		[]any{"Nodes deleted: 1", "Relationships deleted: 1"},
	})
}
