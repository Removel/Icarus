package svc

import (
	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/access/api/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/access"
	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/zrpc"
)

type ServiceContext struct {
	Access      access.Access
	ForwardAuth rest.Middleware
}

func NewServiceContext(c config.Config) *ServiceContext {
	return &ServiceContext{
		Access:      access.NewAccess(zrpc.MustNewClient(c.AccessRPC)),
		ForwardAuth: common.ForwardAuth,
	}
}
