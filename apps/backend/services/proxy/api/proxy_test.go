package main

import (
	"testing"
	"time"

	"github.com/Removel/Icarus/apps/backend/services/proxy/api/internal/config"
	"github.com/zeromicro/go-zero/core/conf"
)

func TestTargetKeys(t *testing.T) {
	var c config.Config
	if err := conf.LoadFromYamlBytes([]byte("Name: test\nPort: 18080\nProxyRPC:\n  Endpoints: [127.0.0.1:18087]\nForwardTimeout: 30s\nTargetKeyEnv:\n  mem: MEMORY_INTERNAL_KEY\n  agent: AGENT_INTERNAL_KEY\n"), &c); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MEMORY_INTERNAL_KEY", "test-mem")
	t.Setenv("AGENT_INTERNAL_KEY", "test-agent")
	keys, err := c.TargetKeys()
	if err != nil || keys["mem"] != "test-mem" || keys["agent"] != "test-agent" {
		t.Fatal("目标密钥未按配置加载")
	}
	for _, value := range []string{"", "  ", "test-invalid\nkey"} {
		t.Setenv("MEMORY_INTERNAL_KEY", value)
		if _, err := c.TargetKeys(); err == nil {
			t.Fatal("不能使用空密钥或非法请求头值启动")
		}
	}
}

func TestProxyAPIConfig(t *testing.T) {
	var c config.Config
	if err := conf.Load("etc/proxy-api.yaml", &c); err != nil {
		t.Fatal(err)
	}
	if c.Port != 18080 || c.Middlewares.Timeout || c.ForwardTimeout != 30*time.Second || len(c.ProxyRPC.Endpoints) != 1 || c.ProxyRPC.Endpoints[0] != "127.0.0.1:18087" {
		t.Fatal("Proxy API 的监听、长连接或 RPC 地址配置不正确")
	}
}
