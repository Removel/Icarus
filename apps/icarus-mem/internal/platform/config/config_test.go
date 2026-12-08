package config

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestLoadEmbeddingConfig(t *testing.T) {
	path := writeWikiConfig(t, "embedding:\n  url: http://localhost:11434/v1/embeddings\n  model: test-model\n  timeout: 10s\n")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Embedding.URL != "http://localhost:11434/v1/embeddings" || cfg.Embedding.Model != "test-model" || cfg.Embedding.Timeout != 10*time.Second {
		t.Fatalf("embedding 文件配置未生效: %+v", cfg.Embedding)
	}
	t.Setenv("ICARUS_MEM_EMBEDDING_URL", "https://example.test/embeddings")
	t.Setenv("ICARUS_MEM_EMBEDDING_MODEL", "env-model")
	t.Setenv("ICARUS_MEM_EMBEDDING_TIMEOUT", "5s")
	cfg, err = Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Embedding.URL != "https://example.test/embeddings" || cfg.Embedding.Model != "env-model" || cfg.Embedding.Timeout != 5*time.Second {
		t.Fatalf("embedding 环境配置未生效: %+v", cfg.Embedding)
	}
}

func TestLoadRejectsInvalidEmbedding(t *testing.T) {
	for _, content := range []string{
		"embedding:\n  url: http://localhost/embed\n",
		"embedding:\n  url: localhost\n  model: test\n",
		"embedding:\n  timeout: 0s\n",
	} {
		if _, err := Load(writeWikiConfig(t, content)); err == nil {
			t.Fatalf("应拒绝配置 %q", content)
		}
	}
}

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

func clearWikiEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"ICARUS_DATA_DIR", "ICARUS_MEM_WIKI_DIR", "ICARUS_MEM_WIKI_MAX_FILE_BYTES", "ICARUS_MEM_WIKI_GIT_AUTHOR_NAME", "ICARUS_MEM_WIKI_GIT_AUTHOR_EMAIL"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
}

func writeWikiConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadWikiDefaults(t *testing.T) {
	clearWikiEnv(t)
	cfg, err := Load(writeWikiConfig(t, "{}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Wiki.Dir != "" || cfg.Wiki.MaxFileBytes != 52428800 || cfg.Wiki.GitAuthorName != "icarus-mem" || cfg.Wiki.GitAuthorEmail != "icarus-mem@local" {
		t.Fatalf("Wiki 默认配置不正确: %+v", cfg.Wiki)
	}
}

func TestLoadWikiDirPriority(t *testing.T) {
	dataDir := t.TempDir()
	tests := []struct {
		name    string
		fileDir string
		envDir  *string
		dataDir string
		want    string
	}{
		{name: "未设置时保持空目录"},
		{name: "回退共享数据目录", dataDir: "  " + dataDir + "  ", want: filepath.Join(dataDir, "wiki")},
		{name: "忽略空白共享目录", dataDir: " \t "},
		{name: "文件优先于共享目录", fileDir: "/file/wiki", dataDir: dataDir, want: "/file/wiki"},
		{name: "环境变量优先于文件", fileDir: "/file/wiki", envDir: stringPointer("/env/wiki"), dataDir: dataDir, want: "/env/wiki"},
		{name: "空环境变量不覆盖文件", fileDir: "/file/wiki", envDir: stringPointer(""), dataDir: dataDir, want: "/file/wiki"},
		{name: "空环境变量允许目录回退", envDir: stringPointer(""), dataDir: dataDir, want: filepath.Join(dataDir, "wiki")},
		{name: "空白配置允许目录回退", fileDir: " \t ", dataDir: dataDir, want: filepath.Join(dataDir, "wiki")},
		{name: "空白环境变量允许目录回退", fileDir: "/file/wiki", envDir: stringPointer(" \t "), dataDir: dataDir, want: filepath.Join(dataDir, "wiki")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearWikiEnv(t)
			t.Setenv("ICARUS_DATA_DIR", tt.dataDir)
			if tt.envDir != nil {
				t.Setenv("ICARUS_MEM_WIKI_DIR", *tt.envDir)
			}
			path := writeWikiConfig(t, "wiki:\n  dir: "+strconv.Quote(tt.fileDir)+"\n")
			cfg, err := Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Wiki.Dir != tt.want {
				t.Fatalf("Wiki.Dir = %q，期望 %q", cfg.Wiki.Dir, tt.want)
			}
		})
	}
}

func stringPointer(value string) *string { return &value }

func TestLoadWikiFileAndEnv(t *testing.T) {
	for _, override := range []bool{false, true} {
		t.Run(strconv.FormatBool(override), func(t *testing.T) {
			clearWikiEnv(t)
			want := Wiki{Dir: "/file/wiki", MaxFileBytes: 1024, GitAuthorName: "测试作者", GitAuthorEmail: "file@example.test"}
			if override {
				t.Setenv("ICARUS_MEM_WIKI_MAX_FILE_BYTES", "2048")
				t.Setenv("ICARUS_MEM_WIKI_GIT_AUTHOR_NAME", "环境作者")
				t.Setenv("ICARUS_MEM_WIKI_GIT_AUTHOR_EMAIL", "env@example.test")
				want.MaxFileBytes, want.GitAuthorName, want.GitAuthorEmail = 2048, "环境作者", "env@example.test"
			}
			cfg, err := Load(writeWikiConfig(t, "wiki:\n  dir: /file/wiki\n  max_file_bytes: 1024\n  git_author_name: 测试作者\n  git_author_email: file@example.test\n"))
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Wiki != want {
				t.Fatalf("Wiki = %+v，期望 %+v", cfg.Wiki, want)
			}
		})
	}
}

func TestLoadRejectsInvalidWiki(t *testing.T) {
	tests := []struct{ field, value string }{
		{"max_file_bytes", "0"},
		{"max_file_bytes", "-1"},
		{"git_author_name", `""`},
		{"git_author_name", `"   "`},
		{"git_author_email", `""`},
		{"git_author_email", `"   "`},
	}
	for _, tt := range tests {
		t.Run(tt.field+tt.value, func(t *testing.T) {
			clearWikiEnv(t)
			_, err := Load(writeWikiConfig(t, "wiki:\n  "+tt.field+": "+tt.value+"\n"))
			if err == nil || !strings.Contains(err.Error(), "wiki."+tt.field) {
				t.Fatalf("无效 Wiki 配置应被拒绝并指出字段，得到 %v", err)
			}
		})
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

func TestFalkorDBRetryConfiguration(t *testing.T) {
	t.Setenv("ICARUS_MEM_FALKORDB_MAX_RETRIES", "-1")
	t.Setenv("ICARUS_MEM_FALKORDB_READ_TIMEOUT", "2s")
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.FalkorDB.MaxRetries != -1 || cfg.FalkorDB.ReadTimeout != 2*time.Second || cfg.FalkorDB.OperationTimeout <= 0 {
		t.Fatalf("重试/时长配置未生效: %+v", cfg.FalkorDB)
	}
	t.Setenv("ICARUS_MEM_FALKORDB_OPERATION_TIMEOUT", "-1s")
	if _, err := Load(""); err == nil {
		t.Fatal("必须拒绝无限/负预算")
	}
}
