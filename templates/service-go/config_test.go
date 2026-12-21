package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "service.yaml")
	t.Setenv("ICARUS_SERVICE_KEY", "sk_process")
	t.Setenv("ICARUS_USER_KEY", "")
	t.Setenv("ICARUS_AGENT_KEY", "")
	if err := os.Unsetenv("ICARUS_AGENT_KEY"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("ICARUS_SERVICE_KEY=sk_file\nICARUS_AGENT_KEY=ak_file\nICARUS_USER_KEY=uk_file\n"), 0600); err != nil {
		t.Fatal(err)
	}
	const config = `server:
  host: 0.0.0.0
  port: 9123
icarus:
  services_url: http://services:18090
  events_url: http://events:18092
  heartbeat_interval: 10s
  request_timeout: 2s
`
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(config)
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ServiceKey != "sk_process" || cfg.AgentKey != "ak_file" || cfg.UserKey != "" {
		t.Fatal("expected process environment to override adjacent .env, even when explicitly empty")
	}
	if cfg.ListenAddr != "0.0.0.0:9123" || cfg.ServicesURL != "http://services:18090" || cfg.EventsURL != "http://events:18092" || cfg.HeartbeatInterval != 10*time.Second || cfg.RequestTimeout != 2*time.Second {
		t.Fatal("YAML settings were not used")
	}
	write(config + "  service_key: secret-in-yaml\n")
	if _, err := loadConfig(path); err == nil || strings.Contains(err.Error(), "secret-in-yaml") {
		t.Fatal("YAML credential was accepted or leaked")
	}
}
