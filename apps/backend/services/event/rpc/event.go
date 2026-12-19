package main

import (
	"context"
	"flag"
	"os"
	"sync"

	"github.com/Removel/Icarus/apps/backend/services/event/rpc/eventpb"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/consumer"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/server"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/svc"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/service"
	"github.com/zeromicro/go-zero/zrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
)

var configFile = flag.String("f", "etc/event.yaml", "配置文件路径")

func main() {
	flag.Parse()

	var c config.Config
	conf.MustLoad(*configFile, &c)
	if port := os.Getenv("EVENT_RPC_PORT"); port != "" {
		c.ListenOn = "127.0.0.1:" + port
		c.PostgresDSN = os.Getenv("ICARUS_BACKEND_DSN")
		c.Queue.URL = "nats://127.0.0.1:" + os.Getenv("NATS_PORT")
		c.ServiceManageRPC.Endpoints = []string{"127.0.0.1:" + os.Getenv("SERVICE_RPC_PORT")}
	}
	ctx, err := svc.NewServiceContext(c)
	if err != nil {
		logx.Must(err)
	}
	defer ctx.Close()

	s := zrpc.MustNewServer(c.RpcServerConf, func(grpcServer *grpc.Server) {
		eventpb.RegisterEventServer(grpcServer, server.NewEventServer(ctx))
		if c.Mode == service.DevMode || c.Mode == service.TestMode {
			reflection.Register(grpcServer)
		}
	})
	defer s.Stop()

	worker, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() { consumer.Run(worker, ctx) })
	defer func() {
		cancel()
		wg.Wait()
	}()

	logx.Infof("%s zRPC %s", c.Name, c.ListenOn)
	s.Start()
}
