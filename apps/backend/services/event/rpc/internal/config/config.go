package config

import (
	"time"

	"github.com/zeromicro/go-zero/zrpc"
)

type Config struct {
	zrpc.RpcServerConf
	PostgresDSN      string
	ServiceManageRPC zrpc.RpcClientConf
	Queue            QueueConfig
}

type QueueConfig struct {
	URL         string
	Stream      string
	Subject     string
	Consumer    string
	MaxAttempts int
	RetryDelay  time.Duration
}
