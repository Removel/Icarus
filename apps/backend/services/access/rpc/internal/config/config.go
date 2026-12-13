package config

import (
	"github.com/Removel/Icarus/apps/backend/common"

	"github.com/zeromicro/go-zero/zrpc"
)

type Config struct {
	zrpc.RpcServerConf
	AgentManageRPC zrpc.RpcClientConf
	PostgresDSN    string
	LoginRedis     common.RedisConfig
}
