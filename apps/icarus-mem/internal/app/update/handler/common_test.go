package handler

import (
	"context"
	"database/sql"
	"testing"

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
	)
	kUpd := service.NewKnowledgeUpdateService(
		db,
		memSvc,
		knowledge.NewKnowledgeService(knowledge.NewKnowledgeRepository(db)),
		docStore,
	)
	chUpd := service.NewChannelUpdateService(db, channel.NewChannelService(channel.NewChannelRepository(db)))
	lUpd := service.NewLinkUpdateService(
		db,
		memSvc,
		channel.NewChannelService(channel.NewChannelRepository(db)),
		link.NewLinkService(link.NewLinkRepository(db)),
	)
	lifeSvc := service.NewLifecycleService(db, memSvc, service.DefaultLifecyclePolicy())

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
