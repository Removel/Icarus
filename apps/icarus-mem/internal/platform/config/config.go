// Package config loads icarus-mem runtime configuration.
package config

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/viper"
)

// envPrefix keeps icarus-mem environment overrides namespaced from the
// repository-level ICARUS_* runtime variables.
const envPrefix = "ICARUS_MEM"

// Config is the complete runtime configuration for icarus-mem.
type Config struct {
	Server   Server   `mapstructure:"server"`
	Log      Log      `mapstructure:"log"`
	Database Database `mapstructure:"database"`
	FalkorDB FalkorDB `mapstructure:"falkordb"`
	Wiki     Wiki     `mapstructure:"wiki"`
}

// Wiki 配置知识文档目录、文件大小上限与 Git 提交作者。
type Wiki struct {
	Dir            string `mapstructure:"dir"`
	MaxFileBytes   int64  `mapstructure:"max_file_bytes"`
	GitAuthorName  string `mapstructure:"git_author_name"`
	GitAuthorEmail string `mapstructure:"git_author_email"`
}

// Server configures the HTTP listener.
type Server struct {
	Host string `mapstructure:"host"`
	Port int    `mapstructure:"port"`
}

// Log 配置 GORM 日志级别；HTTP 访问日志使用 Gin 默认日志器。
type Log struct {
	Level string `mapstructure:"level"`
}

// Database configures the optional GORM connection. An empty DSN leaves the
// database unconnected.
type Database struct {
	DSN string `mapstructure:"dsn"`
}

// FalkorDB 保存现有图数据库容器的连接配置；目前不建立客户端连接。
type FalkorDB struct {
	Address  string `mapstructure:"address"`
	Username string `mapstructure:"username"`
	Password string `mapstructure:"password"`
	Graph    string `mapstructure:"graph"`
}

// Addr returns the host:port address the HTTP server listens on.
func (c Config) Addr() string {
	return net.JoinHostPort(c.Server.Host, strconv.Itoa(c.Server.Port))
}

// Load reads configuration from path. When path is empty it looks for
// config.yaml in the working directory and in apps/icarus-mem. Environment
// variables prefixed with ICARUS_MEM (for example ICARUS_MEM_SERVER_PORT)
// override file values and defaults.
func Load(path string) (Config, error) {
	v := viper.New()
	v.SetConfigType("yaml")
	v.SetEnvPrefix(envPrefix)
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	if path != "" {
		v.SetConfigFile(path)
	} else {
		v.SetConfigName("config")
		v.AddConfigPath(".")
		v.AddConfigPath("apps/icarus-mem")
	}

	v.SetDefault("server.host", "127.0.0.1")
	v.SetDefault("server.port", 8081)
	v.SetDefault("log.level", "info")
	v.SetDefault("database.dsn", "")
	v.SetDefault("falkordb.address", "127.0.0.1:16379")
	v.SetDefault("falkordb.username", "")
	v.SetDefault("falkordb.password", "")
	v.SetDefault("falkordb.graph", "icarus_mem")
	v.SetDefault("wiki.dir", "")
	v.SetDefault("wiki.max_file_bytes", 50<<20)
	v.SetDefault("wiki.git_author_name", "icarus-mem")
	v.SetDefault("wiki.git_author_email", "icarus-mem@local")

	if err := v.ReadInConfig(); err != nil {
		var notFound viper.ConfigFileNotFoundError
		if path != "" || !errors.As(err, &notFound) {
			return Config{}, fmt.Errorf("load config: %w", err)
		}
	}

	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		return Config{}, fmt.Errorf("decode config: %w", err)
	}
	if strings.TrimSpace(cfg.Wiki.Dir) == "" {
		if dataDir := strings.TrimSpace(os.Getenv("ICARUS_DATA_DIR")); dataDir != "" {
			cfg.Wiki.Dir = filepath.Join(dataDir, "wiki")
		}
	}
	if err := cfg.validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c Config) validate() error {
	if strings.TrimSpace(c.Server.Host) == "" {
		return errors.New("config: server.host must not be empty")
	}
	if c.Server.Port < 1 || c.Server.Port > 65535 {
		return fmt.Errorf("config: server.port must be between 1 and 65535, got %d", c.Server.Port)
	}
	switch c.Log.Level {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("config: log.level must be one of debug, info, warn, error, got %q", c.Log.Level)
	}
	if c.Wiki.MaxFileBytes <= 0 {
		return errors.New("config: wiki.max_file_bytes 必须大于 0")
	}
	if strings.TrimSpace(c.Wiki.GitAuthorName) == "" {
		return errors.New("config: wiki.git_author_name 不得为空")
	}
	if strings.TrimSpace(c.Wiki.GitAuthorEmail) == "" {
		return errors.New("config: wiki.git_author_email 不得为空")
	}
	return nil
}
