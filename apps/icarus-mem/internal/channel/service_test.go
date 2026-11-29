package channel

import (
	"context"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestChannelServiceCreate(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tx, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 user=unused dbname=unused sslmode=disable"), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	repo := NewChannelRepository(nil)
	item := &Channel{Name: "主题", Description: "主题范围"}
	if err := NewChannelService(repo).Create(ctx, tx, item); err != nil || item.ID.Version() != 7 || item.Status != "active" {
		t.Fatalf("创建失败: %+v %v", item, err)
	}
}
