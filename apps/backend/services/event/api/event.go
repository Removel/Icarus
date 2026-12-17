package main

import (
	"flag"
	"net/http"

	"github.com/Removel/Icarus/apps/backend/services/event/api/internal/handler"
	pb "github.com/Removel/Icarus/apps/backend/services/event/rpc/eventpb"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/zrpc"
)

var configFile = flag.String("f", "etc/event-api.yaml", "配置文件路径")

type config struct {
	rest.RestConf
	EventRPC zrpc.RpcClientConf
}

func main() {
	flag.Parse()

	var c config
	conf.MustLoad(*configFile, &c)
	conn := zrpc.MustNewClient(c.EventRPC).Conn()
	defer conn.Close()
	server := newServer(c.RestConf, pb.NewEventClient(conn))
	defer server.Stop()

	logx.Infof("%s HTTP %s:%d", c.Name, c.Host, c.Port)
	server.Start()
}

func newServer(c rest.RestConf, client pb.EventClient) *rest.Server {
	server := rest.MustNewServer(c)
	handler.RegisterEvents(server, client)
	server.AddRoute(rest.Route{
		Method: http.MethodGet,
		Path:   "/healthz",
		Handler: func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		},
	})
	return server
}
