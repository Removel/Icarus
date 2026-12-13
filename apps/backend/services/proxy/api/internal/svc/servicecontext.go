package svc

import (
	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/proxy/api/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/proxy"
	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/zrpc"
)

type ServiceContext struct {
	Config      config.Config
	ForwardAuth rest.Middleware
	Proxy       proxy.Proxy
}

func NewServiceContext(c config.Config) *ServiceContext {
	return &ServiceContext{
		Config:      c,
		ForwardAuth: common.ForwardAuth,
		Proxy:       proxy.NewProxy(zrpc.MustNewClient(c.ProxyRPC)),
	}
}
