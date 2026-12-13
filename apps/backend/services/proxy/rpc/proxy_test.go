package main

import (
	"testing"

	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/internal/config"
	"github.com/zeromicro/go-zero/core/conf"
)

func TestProxyRPCConfig(t *testing.T) {
	t.Setenv("ICARUS_BACKEND_ETCD_ENDPOINT", "")
	var c config.Config
	if err := conf.Load("etc/proxy.yaml", &c, conf.UseEnv()); err != nil {
		t.Fatal(err)
	}
	if c.ListenOn != "127.0.0.1:18087" || c.Health || len(c.AccessRPC.Endpoints) != 1 || c.AccessRPC.Endpoints[0] != "127.0.0.1:18085" {
		t.Fatal("Proxy RPC 的监听、健康检查或 Access 地址配置不正确")
	}
}
