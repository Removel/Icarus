package config

import (
	"github.com/Removel/Icarus/apps/backend/common"

	"github.com/zeromicro/go-zero/zrpc"
)

type Config struct {
	zrpc.RpcServerConf
	DeviceManageRPC zrpc.RpcClientConf
	LoginRedis      common.RedisConfig
}
