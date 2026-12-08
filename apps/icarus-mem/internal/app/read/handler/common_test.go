package handler

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/FalkorDB/falkordb-go/v2"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/read/service"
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

func newReadHandlerTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=unused"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func newReadHandlerTestRouter(t *testing.T, db *gorm.DB, docStore docstore.DocumentStore) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(response.RecoveryMiddleware(), response.ErrorMiddleware())
	app := r.Group("/api/app")

	memSvc := memory.NewMemoryService(memory.NewMemoryRepository(db))
	chSvc := channel.NewChannelService(channel.NewChannelRepository(db))
	evSvc := event.NewEventService(event.NewEventRepository(db))
	ruSvc := rule.NewRuleService(rule.NewRuleRepository(db))
	enSvc := entity.NewEntityService(entity.NewEntityRepository(db))
	knSvc := knowledge.NewKnowledgeService(knowledge.NewKnowledgeRepository(db))
	lnSvc := link.NewLinkService(link.NewLinkRepository(db))

	NewReadHandler(service.NewReadService(db, memSvc, evSvc, ruSvc, enSvc, knSvc, lnSvc, docStore)).RegisterRoutes(app)
	NewSearchHandler(service.NewSearchService(db, memSvc, chSvc, evSvc, ruSvc, enSvc, knSvc, lnSvc, testEmbedder{})).RegisterRoutes(app)
	NewGraphReadHandler(service.NewGraphReadService(db, memSvc, chSvc, evSvc, ruSvc, enSvc, knSvc, lnSvc, handlerGraphReader{}, time.Second)).RegisterRoutes(app)
	return r
}

type handlerGraphReader struct{}

func (handlerGraphReader) Read(_ context.Context, q string, p map[string]any) (*falkordb.QueryResult, error) {
	rows := []any{}
	if strings.Contains(q, "RETURN s.id AS id") {
		rows = append(rows, []any{[]any{int64(falkordb.VALUE_STRING), fmt.Sprint(p["id"])}})
	}
	return falkordb.QueryResultNew(&falkordb.Graph{}, []any{[]any{[]any{int64(falkordb.COLUMN_SCALAR), "id"}}, rows, []any{}})
}

type testEmbedder struct{}

func (testEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	result := make([][]float32, len(texts))
	for i := range texts {
		result[i] = []float32{1, 0, 0}
	}
	return result, nil
}
