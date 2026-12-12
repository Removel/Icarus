package common

import "github.com/redis/go-redis/v9"

type RedisConfig struct {
	Addr     string
	Password string `json:",optional"`
	DB       int    `json:",default=0"`
}

func NewRedis(c RedisConfig) *redis.Client {
	return redis.NewClient(&redis.Options{Addr: c.Addr, Password: c.Password, DB: c.DB})
}
