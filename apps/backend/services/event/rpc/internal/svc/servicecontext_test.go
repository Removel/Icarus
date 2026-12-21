package svc_test

import (
	"testing"
	"time"

	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/testutil"

	"github.com/zeromicro/go-zero/core/conf"
)

func TestLocalRPCConfig(t *testing.T) {
	var c config.Config
	if err := conf.Load("../../etc/event.yaml", &c); err != nil {
		t.Fatal(err)
	}
	if c.PostgresDSN == "" || c.Queue.Stream != "ICARUS_EVENT" || c.Queue.Subject != "icarus.event.incoming" || c.Queue.Consumer != "event_dispatcher" || c.Queue.MaxAttempts != 5 || c.Queue.RetryDelay != 10*time.Second {
		t.Fatal("事件存储或队列配置错误")
	}
	c.Queue.URL = testutil.StartNATS(t)
	ctx, err := svc.NewServiceContext(c)
	if err != nil {
		t.Fatal(err)
	}
	defer ctx.Close()
	if ctx.Events == nil {
		t.Fatal("未装配事件存储")
	}
	if c.ListenOn != "127.0.0.1:18091" || !c.Health || c.DevServer.Enabled {
		t.Fatal("Event RPC 应只监听本地服务端口并启用标准健康检查")
	}
}
