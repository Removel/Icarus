package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDefaults(t *testing.T) {
	for _, key := range []string{
		"ICARUS_MEM_SERVER_HOST",
		"ICARUS_MEM_SERVER_PORT",
		"ICARUS_MEM_LOG_LEVEL",
		"ICARUS_MEM_DATABASE_DSN",
	} {
		t.Setenv(key, "")
	}

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Server.Host != "127.0.0.1" || cfg.Server.Port != 8081 || cfg.Log.Level != "info" {
		t.Fatalf("Load() = %+v, want defaults", cfg)
	}
	if cfg.Database.DSN != "" {
		t.Fatalf("Database.DSN = %q, want empty default", cfg.Database.DSN)
	}
	if got, want := cfg.Addr(), "127.0.0.1:8081"; got != want {
		t.Fatalf("Addr() = %q, want %q", got, want)
	}
}

func TestLoadDatabaseDSNFromEnv(t *testing.T) {
	t.Setenv("ICARUS_MEM_DATABASE_DSN", "postgres://user:pass@127.0.0.1:5432/icarus_mem")

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if want := "postgres://user:pass@127.0.0.1:5432/icarus_mem"; cfg.Database.DSN != want {
		t.Fatalf("Database.DSN = %q, want %q", cfg.Database.DSN, want)
	}
}

func TestLoadFileWithEnvOverride(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	content := "server:\n  host: 0.0.0.0\n  port: 9000\nlog:\n  level: debug\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	t.Setenv("ICARUS_MEM_SERVER_PORT", "9100")

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Server.Host != "0.0.0.0" || cfg.Server.Port != 9100 || cfg.Log.Level != "debug" {
		t.Fatalf("Load() = %+v, want file values with env port override", cfg)
	}
}

func TestLoadFalkorDBConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	content := "falkordb:\n  address: localhost:16379\n  username: default\n  password: test-password\n  graph: test_graph\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	t.Setenv("ICARUS_MEM_FALKORDB_ADDRESS", "127.0.0.1:26379")
	t.Setenv("ICARUS_MEM_FALKORDB_USERNAME", "test-user")
	t.Setenv("ICARUS_MEM_FALKORDB_PASSWORD", "env-test-password")
	t.Setenv("ICARUS_MEM_FALKORDB_GRAPH", "env_graph")

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.FalkorDB.Address != "127.0.0.1:26379" || cfg.FalkorDB.Username != "test-user" ||
		cfg.FalkorDB.Password != "env-test-password" || cfg.FalkorDB.Graph != "env_graph" {
		t.Fatal("FalkorDB 配置未正确应用环境变量覆盖")
	}
}

func TestLoadFalkorDBFromFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	content := "falkordb:\n  address: localhost:16379\n  username: default\n  password: test-password\n  graph: test_graph\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	for _, key := range []string{"ADDRESS", "USERNAME", "PASSWORD", "GRAPH"} {
		t.Setenv("ICARUS_MEM_FALKORDB_"+key, "")
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.FalkorDB.Address != "localhost:16379" || cfg.FalkorDB.Username != "default" ||
		cfg.FalkorDB.Password != "test-password" || cfg.FalkorDB.Graph != "test_graph" {
		t.Fatal("FalkorDB 配置未正确读取文件值")
	}
}

func TestLoadRejectsInvalidPort(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("server:\n  port: 70000\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	if _, err := Load(path); err == nil {
		t.Fatal("Load() error = nil, want invalid port error")
	}
}
