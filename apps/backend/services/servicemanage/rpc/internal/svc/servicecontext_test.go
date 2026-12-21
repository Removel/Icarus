package svc_test

import (
	"testing"
	"time"

	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/svc"

	"github.com/zeromicro/go-zero/core/conf"
)

func TestLocalRPCConfig(t *testing.T) {
	var c config.Config
	if err := conf.Load("../../etc/servicemanage.yaml", &c); err != nil {
		t.Fatal(err)
	}
	if c.StatusTTL != 90*time.Second || c.RedisAddr == "" || c.PostgresDSN == "" {
		t.Fatal("应配置 PostgreSQL、Redis 和 90 秒的心跳过期时间")
	}
	ctx, err := svc.NewServiceContext(c)
	if err != nil {
		t.Fatal(err)
	}
	defer ctx.Close()
	if ctx.Services == nil || ctx.Statuses == nil {
		t.Fatal("服务记录和状态模型必须完成初始化")
	}
	if c.ListenOn != "127.0.0.1:18089" || !c.Health || c.DevServer.Enabled {
		t.Fatal("RPC 应仅监听本地服务端口并开启标准健康检查")
	}
	c.StatusTTL = 0
	if _, err := svc.NewServiceContext(c); err == nil {
		t.Fatal("不允许心跳永久有效")
	}
}
