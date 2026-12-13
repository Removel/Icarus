package main

import (
	"flag"

	"github.com/Removel/Icarus/apps/backend/services/proxy/api/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/proxy/api/internal/handler"
	"github.com/Removel/Icarus/apps/backend/services/proxy/api/internal/svc"
	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/rest/router"
)

var configFile = flag.String("f", "etc/proxy-api.yaml", "配置文件")

func main() {
	flag.Parse()
	var c config.Config
	conf.MustLoad(*configFile, &c)
	keys, err := c.TargetKeys()
	if err != nil {
		logx.Must(err)
	}
	ctx := svc.NewServiceContext(c)
	httpx.SetErrorHandler(handler.ErrorResponse)

	// 固定路由优先。动态转发直接使用原始 ResponseWriter，保留 Flush 和 Hijack。
	r := router.NewRouter()
	r.SetNotFoundHandler(ctx.ForwardAuth(handler.ProxyHandler(ctx.Proxy, keys, c.ForwardTimeout)))
	server := rest.MustNewServer(c.RestConf, rest.WithRouter(r))
	defer server.Stop()
	handler.RegisterHandlers(server, ctx)
	logx.Infof("%s HTTP %s:%d", c.Name, c.Host, c.Port)
	server.Start()
}
