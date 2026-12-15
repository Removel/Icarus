package svc

import (
	"strings"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/access"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/api/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanage"

	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/zrpc"
)

type ServiceContext struct {
	ForwardAuth rest.Middleware
	Access      access.Access
	Manager     devicemanage.DeviceManage
	ManagerKey  string
}

func NewServiceContext(c config.Config) *ServiceContext {
	key := common.ManagerKey()
	if strings.TrimSpace(key) == "" {
		panic("请设置 ICARUS_BACKEND_MANAGER_KEY")
	}
	return &ServiceContext{
		ForwardAuth: common.ForwardAuth,
		ManagerKey:  key,
		Access:      access.NewAccess(zrpc.MustNewClient(c.AccessRPC)),
		Manager:     devicemanage.NewDeviceManage(zrpc.MustNewClient(c.DeviceManageRPC)),
	}
}
