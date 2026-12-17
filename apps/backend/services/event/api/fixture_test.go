package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	pb "github.com/Removel/Icarus/apps/backend/services/event/rpc/eventpb"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/rest"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/test/bufconn"
)

const eventID = "550e8400-e29b-41d4-a716-446655440000"

const sourceID = "550e8400-e29b-41d4-a716-446655440001"

type eventRPC struct {
	pb.UnimplementedEventServer
	t *testing.T
}

func (s eventRPC) checkAuth(ctx context.Context, want string) {
	s.t.Helper()
	values := metadata.ValueFromIncomingContext(ctx, "authorization")
	if len(values) != 1 || values[0] != "Bearer "+want || len(metadata.ValueFromIncomingContext(ctx, "service_id")) != 0 {
		s.t.Error("应仅透传单个来源凭据，不得透传客户端声明的服务身份")
	}
}

func routes(t *testing.T) http.Handler {
	t.Helper()
	var c config
	if err := conf.Load("etc/event-api.yaml", &c); err != nil {
		t.Fatal(err)
	}
	listener := bufconn.Listen(1 << 20)
	rpc := grpc.NewServer()
	pb.RegisterEventServer(rpc, eventRPC{t: t})
	go rpc.Serve(listener)
	t.Cleanup(rpc.Stop)
	conn, err := grpc.NewClient("passthrough:///event", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	server := newServer(c.RestConf, pb.NewEventClient(conn))
	t.Cleanup(server.Stop)
	h, err := rest.NewServerless(server)
	if err != nil {
		t.Fatal(err)
	}
	return http.HandlerFunc(h.Serve)
}

func request(t *testing.T, h http.Handler, method, path, body string, code int, keys ...string) any {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("service_id", "forged")
	for _, key := range keys {
		r.Header.Add("Authorization", "Bearer "+key)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var out map[string]any
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &out) != nil || out["code"] != float64(code) || out["message"] == nil {
		t.Fatalf("%s %s 期望业务码 %d，实际 HTTP %d：%s", method, path, code, w.Code, w.Body.String())
	}
	if data, ok := out["data"]; !ok || (code != 0 && (data != nil || strings.Contains(w.Body.String(), "private"))) {
		t.Fatal("响应缺少 data 或泄露错误详情")
	}
	return out["data"]
}
