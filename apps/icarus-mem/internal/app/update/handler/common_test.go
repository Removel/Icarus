package handler

import (
	"context"
	"database/sql"
	"testing"

	"github.com/FalkorDB/falkordb-go/v2"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/update/service"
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

	memSvc := memory.NewMemoryService(memory.NewMemoryRepository(db))
	memUpd := service.NewMemoryUpdateService(
		db,
		memSvc,
		event.NewEventService(event.NewEventRepository(db)),
		rule.NewRuleService(rule.NewRuleRepository(db)),
		entity.NewEntityService(entity.NewEntityRepository(db)),
		new(testGraphWriter), 5000000000, testEmbedder{})
	kUpd := service.NewKnowledgeUpdateService(
		db,
		memSvc,
		knowledge.NewKnowledgeService(knowledge.NewKnowledgeRepository(db)),
		docStore,
		new(testGraphWriter), 5000000000, testEmbedder{})
	chUpd := service.NewChannelUpdateService(db, channel.NewChannelService(channel.NewChannelRepository(db)), new(testGraphWriter), 5000000000)
	lUpd := service.NewLinkUpdateService(
		db,
		memSvc,
		channel.NewChannelService(channel.NewChannelRepository(db)),
		link.NewLinkService(link.NewLinkRepository(db)),
		new(testGraphWriter), 5000000000)
	lifeSvc := service.NewLifecycleService(db, memSvc, service.DefaultLifecyclePolicy(), new(testGraphWriter), 5000000000)

	NewMemoryUpdateHandler(memUpd).RegisterRoutes(app)
	NewKnowledgeUpdateHandler(kUpd).RegisterRoutes(app)
	NewChannelUpdateHandler(chUpd).RegisterRoutes(app)
	NewLinkUpdateHandler(lUpd).RegisterRoutes(app)
	NewLifecycleHandler(lifeSvc).RegisterRoutes(app)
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

type testEmbedder struct{}

func (testEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	result := make([][]float32, len(texts))
	for i := range texts {
		result[i] = []float32{1, 2, 3}
	}
	return result, nil
}
