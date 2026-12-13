package config

import (
	"github.com/Removel/Icarus/apps/backend/common"

	"github.com/zeromicro/go-zero/zrpc"
)

type Config struct {
	zrpc.RpcServerConf
	PostgresDSN      string
	PairRedis        common.RedisConfig
	AllowedEndpoints []string `json:",optional"`
}
