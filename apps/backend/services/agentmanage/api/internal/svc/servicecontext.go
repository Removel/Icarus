package svc

import (
	"strings"
	"sync"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/access"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/api/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/agentmanage"

	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/zrpc"
)

type ServiceContext struct {
	// 只串行化单个管理 API 内涉及登录态撤销的写操作，不阻塞状态查询和登录。
	Lifecycle   sync.Mutex
	ForwardAuth rest.Middleware
	Access      access.Access
	Manager     agentmanage.AgentManage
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
		Manager:     agentmanage.NewAgentManage(zrpc.MustNewClient(c.AgentManageRPC)),
	}
}
