package main

import (
	"flag"
	"os"

	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/server"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/service"
	"github.com/zeromicro/go-zero/zrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
)

var configFile = flag.String("f", "etc/servicemanage.yaml", "配置文件路径")

func main() {
	flag.Parse()

	var c config.Config
	conf.MustLoad(*configFile, &c)
	if port := os.Getenv("SERVICE_RPC_PORT"); port != "" {
		c.ListenOn = "127.0.0.1:" + port
		c.RedisAddr = "127.0.0.1:" + os.Getenv("REDIS_PORT")
		c.PostgresDSN = os.Getenv("ICARUS_BACKEND_DSN")
	}
	ctx, err := svc.NewServiceContext(c)
	if err != nil {
		logx.Must(err)
	}
	defer ctx.Close()

	s := zrpc.MustNewServer(c.RpcServerConf, func(grpcServer *grpc.Server) {
		servicemanagepb.RegisterServiceManageServer(grpcServer, server.NewServiceManageServer(ctx))
		if c.Mode == service.DevMode || c.Mode == service.TestMode {
			reflection.Register(grpcServer)
		}
	})
	s.AddUnaryInterceptors(server.ServiceAuth(ctx.Services))
	defer s.Stop()

	logx.Infof("%s zRPC %s", c.Name, c.ListenOn)
	s.Start()
}
