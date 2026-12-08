package service

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/read/dto"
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
		result[i] = []float32{1, 0, 0}
	}
	return result, nil
}

type embedFunc func(context.Context, []string) ([][]float32, error)

func (f embedFunc) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	return f(ctx, texts)
}

func newReadTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=unused"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func newTestReadService(db *gorm.DB, docStore docstore.DocumentStore) *ReadService {
	return NewReadService(
		db,
		memory.NewMemoryService(memory.NewMemoryRepository(db)),
		event.NewEventService(event.NewEventRepository(db)),
		rule.NewRuleService(rule.NewRuleRepository(db)),
		entity.NewEntityService(entity.NewEntityRepository(db)),
		knowledge.NewKnowledgeService(knowledge.NewKnowledgeRepository(db)),
		link.NewLinkService(link.NewLinkRepository(db)),
		docStore,
	)
}

func newTestSearchService(db *gorm.DB) *SearchService {
	return NewSearchService(
		db,
		memory.NewMemoryService(memory.NewMemoryRepository(db)),
		channel.NewChannelService(channel.NewChannelRepository(db)),
		event.NewEventService(event.NewEventRepository(db)),
		rule.NewRuleService(rule.NewRuleRepository(db)),
		entity.NewEntityService(entity.NewEntityRepository(db)),
		knowledge.NewKnowledgeService(knowledge.NewKnowledgeRepository(db)),
		link.NewLinkService(link.NewLinkRepository(db)),
		testEmbedder{},
	)
}

func newTestGraphReadService(db *gorm.DB) *GraphReadService {
	return NewGraphReadService(
		db,
		memory.NewMemoryService(memory.NewMemoryRepository(db)),
		channel.NewChannelService(channel.NewChannelRepository(db)),
		event.NewEventService(event.NewEventRepository(db)),
		rule.NewRuleService(rule.NewRuleRepository(db)),
		entity.NewEntityService(entity.NewEntityRepository(db)),
		knowledge.NewKnowledgeService(knowledge.NewKnowledgeRepository(db)),
		link.NewLinkService(link.NewLinkRepository(db)),
		nil, 5*time.Second,
	)
}

func TestReadServicesUnavailable(t *testing.T) {
	if _, err := newTestReadService(nil, nil).BatchGet(context.Background(), dto.BatchGetRequest{IDs: []uuid.UUID{uuid.Must(uuid.NewV7())}}); err == nil {
		t.Fatal("nil db 必须报错")
	}
}
