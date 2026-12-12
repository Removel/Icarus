// Code scaffolded by goctl. Safe to edit.
// goctl 1.11.0

package main

import (
	"flag"

	"github.com/Removel/Icarus/apps/backend/services/proxy/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/proxy/internal/handler"
	"github.com/Removel/Icarus/apps/backend/services/proxy/internal/svc"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/rest"
)

var configFile = flag.String("f", "etc/proxy.yaml", "配置文件路径")

func main() {
	flag.Parse()

	var c config.Config
	conf.MustLoad(*configFile, &c)

	server := rest.MustNewServer(c.RestConf)
	defer server.Stop()

	ctx := svc.NewServiceContext(c)
	handler.RegisterHandlers(server, ctx)

	logx.Infof("%s HTTP %s:%d", c.Name, c.Host, c.Port)
	server.Start()
}
