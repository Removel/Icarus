package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/credential"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/model"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func bootstrapDB(t *testing.T) *gorm.DB {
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
	if err := db.AutoMigrate(&model.Service{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestBootstrapRegistersOnce(t *testing.T) {
	db, dir := bootstrapDB(t), t.TempDir()
	ctx := t.Context()
	key := strings.Repeat("ab", 32)
	if err := seed(ctx, db, dir, key, "http://agent:9000"); err != nil {
		t.Fatal(err)
	}
	files := make(map[string]string)
	store := model.NewStore(db)
	for _, name := range []string{"webui", "agent"} {
		row, err := store.ByName(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		if !row.Enabled || !row.AllowUserControl || row.AllowAgentControl || row.UserKeyHash == nil || len(row.AgentKeyEncrypted) != 0 {
			t.Fatalf("%s 的默认权限或凭据错误", name)
		}
		if name == "agent" && (row.URL == nil || *row.URL != "http://agent:9000") || name == "webui" && row.URL != nil {
			t.Fatal("默认服务地址错误")
		}
		path := filepath.Join(dir, name, ".env")
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("配置文件权限不正确：%v", err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		files[path] = string(data)
		values := map[string]string{}
		for line := range strings.Lines(string(data)) {
			k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
			values[k] = v
		}
		if values["SERVICE_ID"] != row.ServiceID || credential.Hash(values["SERVICE_KEY"]) != row.ServiceKeyHash || credential.Hash(values["USER_KEY"]) != *row.UserKeyHash || strings.Contains(string(data), key) {
			t.Fatal("输出凭据必须与注册记录匹配，不能输出主密钥")
		}
	}
	if err := seed(ctx, db, dir, key, "http://other:9000"); err != nil {
		t.Fatal(err)
	}
	if rows, err := store.List(ctx); err != nil || len(rows) != 2 {
		t.Fatalf("重跑产生额外记录：%v", err)
	}
	for path, old := range files {
		data, err := os.ReadFile(path)
		if err != nil || string(data) != old {
			t.Fatal("重跑覆盖了已有凭据")
		}
	}
	agent, err := store.ByName(ctx, "agent")
	if err != nil || *agent.URL != "http://agent:9000" {
		t.Fatal("重跑修改了已有 URL")
	}
}

func TestBootstrapRollback(t *testing.T) {
	db, dir := bootstrapDB(t), t.TempDir()
	key := strings.Repeat("ab", 32)
	for _, tc := range []struct{ key, url string }{{"bad", ""}, {key, "invalid"}} {
		if err := seed(t.Context(), db, dir, tc.key, tc.url); err == nil {
			t.Fatal("错误配置不能初始化成功")
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "agent"), 0700); err != nil && !os.IsExist(err) {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "agent", ".env")
	if err := os.WriteFile(path, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := seed(t.Context(), db, dir, key, ""); err == nil {
		t.Fatal("已有文件时必须拒绝覆盖")
	}
	if rows, err := model.NewStore(db).List(t.Context()); err != nil || len(rows) != 0 {
		t.Fatal("注册失败后应回滚数据库")
	}
	if _, err := os.Stat(filepath.Join(dir, "webui", ".env")); !os.IsNotExist(err) {
		t.Fatal("注册失败后不得残留本次生成的凭据")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "existing" {
		t.Fatal("已有配置不应受影响")
	}
}
