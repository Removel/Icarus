package main

import (
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/Removel/Icarus/sdk/go/service"
	"github.com/joho/godotenv"
	"go.yaml.in/yaml/v3"
)

// 仅添加非敏感业务配置；凭据不属于 YAML 结构。
type fileConfig struct {
	Server struct {
		Host string `yaml:"host"`
		Port int    `yaml:"port"`
	} `yaml:"server"`
	Icarus struct {
		ServicesURL       string        `yaml:"services_url"`
		EventsURL         string        `yaml:"events_url"`
		HeartbeatInterval time.Duration `yaml:"heartbeat_interval"`
		RequestTimeout    time.Duration `yaml:"request_timeout"`
	} `yaml:"icarus"`
	Log struct {
		Level slog.Level `yaml:"level"`
	} `yaml:"log"`
}

func loadConfig(path string) (service.Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return service.Config{}, err
	}
	defer f.Close()
	var file fileConfig
	file.Server.Host, file.Server.Port = "127.0.0.1", 9000
	dec := yaml.NewDecoder(f)
	dec.KnownFields(true)
	if dec.Decode(&file) != nil || dec.Decode(new(any)) != io.EOF {
		return service.Config{}, errors.New("配置格式或字段无效，请对照 config.example.yaml；凭据只能放在环境变量或 .env")
	}
	if file.Server.Host == "" || file.Server.Port < 1 || file.Server.Port > 65535 {
		return service.Config{}, errors.New("请检查 server.host 和 server.port")
	}
	// 只读取指定配置文件旁的 .env，不修改进程环境；显式空值也优先。
	fileEnv, err := godotenv.Read(filepath.Join(filepath.Dir(path), ".env"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return service.Config{}, errors.New("无法读取或解析 .env")
	}
	get := func(name string) string {
		if value, ok := os.LookupEnv(name); ok {
			return value
		}
		return fileEnv[name]
	}
	slog.SetLogLoggerLevel(file.Log.Level)
	return service.Config{
		ListenAddr:        net.JoinHostPort(file.Server.Host, strconv.Itoa(file.Server.Port)),
		ServicesURL:       file.Icarus.ServicesURL,
		EventsURL:         file.Icarus.EventsURL,
		HeartbeatInterval: file.Icarus.HeartbeatInterval,
		RequestTimeout:    file.Icarus.RequestTimeout,
		ServiceKey:        get("ICARUS_SERVICE_KEY"),
		AgentKey:          get("ICARUS_AGENT_KEY"),
		UserKey:           get("ICARUS_USER_KEY"),
	}, nil
}
