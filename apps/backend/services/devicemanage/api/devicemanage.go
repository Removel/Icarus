// Code scaffolded by goctl. Safe to edit.
// goctl 1.11.0

package main

import (
	"flag"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/api/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/api/internal/handler"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/api/internal/svc"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/rest"
)

var configFile = flag.String("f", "etc/devicemanage-api.yaml", "配置文件路径")

func main() {
	flag.Parse()

	var c config.Config
	conf.MustLoad(*configFile, &c)

	common.RegisterHTTP()
	server := rest.MustNewServer(c.RestConf)
	defer server.Stop()

	ctx := svc.NewServiceContext(c)
	handler.RegisterHandlers(server, ctx)

	logx.Infof("%s HTTP %s:%d", c.Name, c.Host, c.Port)
	server.Start()
}
