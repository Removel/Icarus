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
	URL            string
	Stream         string
	Subject        string
	Consumer       string
	UrgentSubject  string `json:",default=icarus.event.urgent"`
	UrgentConsumer string `json:",default=event_dispatcher_urgent"`
	MaxAttempts    int
	RetryDelay     time.Duration
}
