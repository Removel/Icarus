package memory

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func serviceTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	connection, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=test"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return connection
}

func TestMemoryServiceCreate(t *testing.T) {
	service := NewMemoryService(NewMemoryRepository(serviceTestDB(t)))
	item := Memory{Kind: "event", Tier: "short", Importance: 0.5, SourceTrust: 1, Source: "conversation"}
	if err := service.Create(context.Background(), nil, &item); err != nil {
		t.Fatal(err)
	}
	if item.ID == uuid.Nil || item.ID.Version() != 7 {
		t.Fatalf("未生成 UUIDv7: %s", item.ID)
	}
	items := []Memory{
		{Kind: "event", Tier: "short", Source: "conversation"},
		{Kind: "rule", Tier: "long", Source: "conversation"},
	}
	if err := service.CreateBatch(context.Background(), nil, items); err != nil {
		t.Fatal(err)
	}
	if items[0].ID.Version() != 7 || items[1].ID.Version() != 7 || items[0].ID == items[1].ID {
		t.Fatal("批量创建必须为每条记忆生成不同的 UUIDv7")
	}
}

func TestMemoryServiceExplicitTx(t *testing.T) {
	base, tx := serviceTestDB(t), serviceTestDB(t)
	baseError := errors.New("不应使用原连接")
	if err := base.Callback().Create().Before("gorm:create").Register("test:base", func(db *gorm.DB) {
		db.AddError(baseError)
	}); err != nil {
		t.Fatal(err)
	}
	service := NewMemoryService(NewMemoryRepository(base))
	item := Memory{Kind: "event", Tier: "short", Source: "conversation"}
	if err := service.Create(context.Background(), tx, &item); err != nil {
		t.Fatalf("绑定后仍使用原连接: %v", err)
	}
	if err := service.Create(context.Background(), nil, &item); !errors.Is(err, baseError) {
		t.Fatalf("显式传 tx 不应修改原 service: %v", err)
	}
}
