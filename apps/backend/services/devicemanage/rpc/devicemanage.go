package main

import (
	"context"
	"flag"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanagepb"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/server"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/svc"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/service"
	"github.com/zeromicro/go-zero/zrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
)

var configFile = flag.String("f", "etc/devicemanage.yaml", "配置文件路径")

func main() {
	flag.Parse()
	keys, err := common.LoadServiceKeys()
	if err != nil {
		logx.Must(err)
	}

	var c config.Config
	conf.MustLoad(*configFile, &c, conf.UseEnv())
	ctx, err := svc.NewServiceContext(c)
	if err != nil {
		logx.Must(err)
	}
	defer ctx.Close()

	s := zrpc.MustNewServer(c.RpcServerConf, func(grpcServer *grpc.Server) {
		devicemanagepb.RegisterDeviceManageServer(grpcServer, server.NewDeviceManageServer(ctx))

		if c.Mode == service.DevMode || c.Mode == service.TestMode {
			reflection.Register(grpcServer)
		}
	})
	s.AddUnaryInterceptors(internalAuth(keys))
	defer s.Stop()

	logx.Infof("%s zRPC %s", c.Name, c.ListenOn)
	s.Start()
}

func internalAuth(keys common.ServiceKeys) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		if common.IsHealthMethod(info.FullMethod) {
			return next(ctx, req)
		}
		expected := keys.Manager
		switch info.FullMethod {
		case devicemanagepb.DeviceManage_OpenSession_FullMethodName,
			devicemanagepb.DeviceManage_CheckSession_FullMethodName,
			devicemanagepb.DeviceManage_CloseSession_FullMethodName,
			devicemanagepb.DeviceManage_RevokeSession_FullMethodName,
			devicemanagepb.DeviceManage_ListSessions_FullMethodName:
			expected = keys.Access
		}
		if err := keys.Check(ctx, expected); err != nil {
			return nil, err
		}
		return next(ctx, req)
	}
}
