package common

import "github.com/redis/go-redis/v9"

// OpenRedis 创建独立客户端，首次请求时连接，由调用方负责关闭。
func OpenRedis(addr, password string) *redis.Client {
	return redis.NewClient(&redis.Options{Addr: addr, Password: password})
}
