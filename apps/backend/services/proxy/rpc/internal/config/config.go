package config

import "github.com/zeromicro/go-zero/zrpc"

type Config struct {
	zrpc.RpcServerConf
	AccessRPC   zrpc.RpcClientConf
	PostgresDSN string
	Targets     map[string]string `json:",optional"`
}
