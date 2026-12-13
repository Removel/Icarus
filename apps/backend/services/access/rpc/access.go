package main

import (
	"context"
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

// 内部撤销另由 internalAuth 限制，不使用终端登录凭据。
var publicMethods = []string{
	accesspb.Access_Login_FullMethodName,
	accesspb.Access_AgentLogin_FullMethodName,
	accesspb.Access_InvalidateAgentLogin_FullMethodName,
}

func main() {
	flag.Parse()
	keys, err := common.LoadServiceKeys()
	if err != nil {
		logx.Must(err)
	}

	var c config.Config
	conf.MustLoad(*configFile, &c, conf.UseEnv())

	ctx, err := svc.NewServiceContext(c, keys.Access)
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
	s.AddUnaryInterceptors(internalAuth(keys))
	defer s.Stop()

	logx.Infof("%s zRPC %s", c.Name, c.ListenOn)
	s.Start()
}

func internalAuth(keys common.ServiceKeys) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		if info.FullMethod == accesspb.Access_InvalidateAgentLogin_FullMethodName {
			if err := keys.Check(ctx, keys.Manager); err != nil {
				return nil, err
			}
		}
		return next(ctx, req)
	}
}
