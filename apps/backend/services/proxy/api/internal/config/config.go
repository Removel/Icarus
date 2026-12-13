// Code scaffolded by goctl. Safe to edit.
// goctl 1.11.0

package config

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/zrpc"
	"golang.org/x/net/http/httpguts"
)

type Config struct {
	rest.RestConf
	ProxyRPC       zrpc.RpcClientConf
	ForwardTimeout time.Duration
	TargetKeyEnv   map[string]string `json:",optional"`
}

// TargetKeys 只在启动时读取密钥。配置和错误消息均不包含密钥值。
func (c Config) TargetKeys() (map[string]string, error) {
	keys := make(map[string]string, len(c.TargetKeyEnv))
	for target, env := range c.TargetKeyEnv {
		key := os.Getenv(env)
		if key == "" || strings.TrimSpace(key) != key || !httpguts.ValidHeaderFieldValue(key) {
			return nil, fmt.Errorf("目标 %s 的内部密钥未配置或格式无效", target)
		}
		keys[target] = key
	}
	return keys, nil
}
