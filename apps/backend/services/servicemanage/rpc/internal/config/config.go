package config

import (
	"time"

	"github.com/zeromicro/go-zero/zrpc"
)

type Config struct {
	zrpc.RpcServerConf
	PostgresDSN string
	RedisAddr   string
	StatusTTL   time.Duration
}
