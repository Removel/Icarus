package main

import (
	"flag"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/accesspb"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/server"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/svc"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/service"
	"github.com/zeromicro/go-zero/zrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
)

var configFile = flag.String("f", "etc/access.yaml", "配置文件路径")

// 只有登录和配对可以在尚未建立登录态时调用。
var publicMethods = []string{
	accesspb.Access_Login_FullMethodName,
	accesspb.Access_Pair_FullMethodName,
}

func main() {
	flag.Parse()

	var c config.Config
	conf.MustLoad(*configFile, &c, conf.UseEnv())

	ctx, err := svc.NewServiceContext(c)
	if err != nil {
		logx.Must(err)
	}
	defer ctx.Close()
	s := zrpc.MustNewServer(c.RpcServerConf, func(grpcServer *grpc.Server) {
		accesspb.RegisterAccessServer(grpcServer, server.NewAccessServer(ctx))
		if c.Mode == service.DevMode || c.Mode == service.TestMode {
			reflection.Register(grpcServer)
		}
	})
	s.AddUnaryInterceptors(common.RequireLogin(ctx.LoginModel.CheckLogin, publicMethods...))
	defer s.Stop()

	logx.Infof("%s zRPC %s", c.Name, c.ListenOn)
	s.Start()
}
