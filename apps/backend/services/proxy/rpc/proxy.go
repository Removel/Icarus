package main

import (
	"flag"
	"fmt"

	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/internal/server"
	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/proxypb"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/core/service"
	"github.com/zeromicro/go-zero/zrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
)

var configFile = flag.String("f", "etc/proxy.yaml", "the config file")

func main() {
	flag.Parse()

	var c config.Config
	conf.MustLoad(*configFile, &c, conf.UseEnv())
	ctx, err := svc.NewServiceContext(c)
	if err != nil {
		panic(err)
	}
	defer ctx.Close()

	s := zrpc.MustNewServer(c.RpcServerConf, func(grpcServer *grpc.Server) {
		proxypb.RegisterProxyServer(grpcServer, server.NewProxyServer(ctx))

		if c.Mode == service.DevMode || c.Mode == service.TestMode {
			reflection.Register(grpcServer)
		}
	})
	defer s.Stop()

	fmt.Printf("Starting rpc server at %s...\n", c.ListenOn)
	s.Start()
}
