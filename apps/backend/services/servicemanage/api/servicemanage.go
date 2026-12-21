package main

import (
	"flag"
	"net/http"
	"os"
	"strconv"

	"github.com/Removel/Icarus/apps/backend/services/servicemanage/api/internal/handler"
	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/rest/router"
	"github.com/zeromicro/go-zero/zrpc"
)

var configFile = flag.String("f", "etc/servicemanage-api.yaml", "配置文件路径")

type config struct {
	rest.RestConf
	ServiceManageRPC zrpc.RpcClientConf
}

func main() {
	flag.Parse()

	var c config
	conf.MustLoad(*configFile, &c)
	if port := os.Getenv("SERVICE_API_PORT"); port != "" {
		var err error
		c.Port, err = strconv.Atoi(port)
		logx.Must(err)
		c.ServiceManageRPC.Endpoints = []string{"127.0.0.1:" + os.Getenv("SERVICE_RPC_PORT")}
	}
	conn := zrpc.MustNewClient(c.ServiceManageRPC).Conn()
	defer conn.Close()
	server := newServer(c.RestConf, pb.NewServiceManageClient(conn))
	defer server.Stop()

	logx.Infof("%s HTTP %s:%d", c.Name, c.Host, c.Port)
	server.Start()
}

func newServer(c rest.RestConf, client pb.ServiceManageClient) *rest.Server {
	// 动态代理使用原始 ResponseWriter，保留 SSE 刷新和 WebSocket 升级能力。
	r := router.NewRouter()
	r.SetNotFoundHandler(handler.Proxy(client))
	server := rest.MustNewServer(c, rest.WithRouter(r))
	handler.RegisterServices(server, client)
	server.AddRoute(rest.Route{
		Method: http.MethodGet,
		Path:   "/healthz",
		Handler: func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		},
	})
	return server
}
