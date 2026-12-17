package model

import (
	"errors"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func serviceFixture(t *testing.T) (*Store, *Service) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { pool.Close() })
	if err := db.AutoMigrate(&Service{}); err != nil {
		t.Fatal(err)
	}
	store := NewStore(db)
	row := &Service{
		ServiceName: "weather", URL: new("https://example.test"),
		ServiceKeyHash: "weather-hash", UserKeyHash: new("user-hash"),
		UserKeyEncrypted: []byte("user-encrypted"), AgentKeyEncrypted: []byte("encrypted"),
		AllowAgentControl: true, AllowUserControl: true,
	}
	if err := store.Create(t.Context(), row); err != nil {
		t.Fatal(err)
	}
	return store, row
}

func TestCreateAndFindService(t *testing.T) {
	store, row := serviceFixture(t)
	ctx := t.Context()
	if row.ServiceID == "" || !row.Enabled || row.CreatedAt.IsZero() {
		t.Fatal("新服务应有 ID、创建时间且默认启用")
	}
	if got, err := store.ByServiceKeyHash(ctx, "weather-hash"); err != nil || got.ServiceID != row.ServiceID {
		t.Fatalf("服务凭据查询失败：%v", err)
	}
	if got, err := store.ByUserKeyHash(ctx, "user-hash"); err != nil || got.ServiceID != row.ServiceID {
		t.Fatalf("用户凭据查询失败：%v", err)
	}
	if _, err := store.ByServiceKeyHash(ctx, "user-hash"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("凭据类型不能混用：%v", err)
	}
}

func TestListServiceVisibility(t *testing.T) {
	store, row := serviceFixture(t)
	ctx := t.Context()
	if err := store.Create(ctx, &Service{ServiceName: "events", ServiceKeyHash: "event-hash"}); err != nil {
		t.Fatal(err)
	}
	items, err := store.List(ctx)
	if err != nil || len(items) != 2 {
		t.Fatalf("服务列表应包含两条记录：%v", err)
	}
	for _, item := range items {
		if item.ServiceKeyHash != "" || item.UserKeyHash != nil || item.UserKeyEncrypted != nil || item.AgentKeyEncrypted != nil {
			t.Fatal("服务列表不应加载凭据")
		}
	}
	if items, err := store.ListControllable(ctx); err != nil || len(items) != 1 || items[0].ServiceID != row.ServiceID {
		t.Fatalf("应只列出允许 Agent 操作的服务：%v", err)
	}
	if _, err := store.Update(ctx, row.ServiceID, func(s *Service) error { s.Enabled = false; return nil }); err != nil {
		t.Fatal(err)
	}
	if items, err := store.ListControllable(ctx); err != nil || len(items) != 0 {
		t.Fatalf("禁用服务不得出现在能力发现列表：%v", err)
	}
}

func TestUpdateServiceZeroValuesAndRollback(t *testing.T) {
	store, row := serviceFixture(t)
	ctx := t.Context()
	rejected := errors.New("取消修改")
	_, err := store.Update(ctx, row.ServiceID, func(s *Service) error {
		s.ServiceName = "rejected"
		return rejected
	})
	if !errors.Is(err, rejected) {
		t.Fatal(err)
	}
	updated, err := store.Update(ctx, row.ServiceID, func(s *Service) error {
		s.Enabled = false
		s.AllowUserControl = false
		s.UserKeyHash = new("new-hash")
		s.UserKeyEncrypted = []byte("new-encrypted")
		s.AllowAgentControl = false
		s.URL = nil
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ByUserKeyHash(ctx, "user-hash"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("旧凭据重置后应失效：%v", err)
	}
	got, err := store.Get(ctx, row.ServiceID)
	if err != nil || got.ServiceName != "weather" || got.Enabled || got.AllowUserControl || got.AllowAgentControl || got.URL != nil || string(got.AgentKeyEncrypted) != "encrypted" {
		t.Fatalf("部分更新应保留零值、未修改的密钥和原名称：%v", err)
	}
	if !updated.UpdatedAt.Equal(got.UpdatedAt) {
		t.Fatal("返回的更新时间必须与数据库记录一致")
	}
}

func TestDeleteService(t *testing.T) {
	store, row := serviceFixture(t)
	ctx := t.Context()
	if err := store.Delete(ctx, row.ServiceID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get(ctx, row.ServiceID); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("删除后仍能查询：%v", err)
	}
	if err := store.Delete(ctx, row.ServiceID); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("重复删除应返回记录不存在：%v", err)
	}
}
