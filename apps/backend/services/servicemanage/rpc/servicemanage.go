package main

import (
	"flag"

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
