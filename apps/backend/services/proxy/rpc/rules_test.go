package main

import (
	"context"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/access"
	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/internal/rule"
	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/internal/server"
	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/internal/svc"
	"net"
	"testing"

	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/proxypb"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

type loginClient struct{ access.Access }

func (loginClient) GetIdentity(ctx context.Context, _ *access.GetIdentityRequest, _ ...grpc.CallOption) (*access.GetIdentityResponse, error) {
	md, _ := metadata.FromOutgoingContext(ctx)
	if len(md.Get("x-device-id")) != 1 || len(md.Get("authorization")) != 1 {
		return nil, status.Error(codes.Unauthenticated, "缺少身份")
	}
	switch md.Get("authorization")[0] {
	case "Bearer user":
		return &access.GetIdentityResponse{IdentityType: "user"}, nil
	case "Bearer agent":
		return &access.GetIdentityResponse{IdentityType: "agent"}, nil
	default:
		return nil, status.Error(codes.Unavailable, "服务不可用")
	}
}
func TestRulesRPC(t *testing.T) {
	m, err := rule.New([]string{"mem"}, nil, func(context.Context, rule.Rule, bool) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	ctx := &svc.ServiceContext{Rules: m, Access: loginClient{}, Config: config.Config{Targets: map[string]string{"mem": "http://localhost:8080"}}}
	srv := grpc.NewServer()
	proxypb.RegisterProxyServer(srv, server.NewProxyServer(ctx))
	l := bufconn.Listen(1024 * 1024)
	go srv.Serve(l)
	t.Cleanup(srv.Stop)
	conn, err := grpc.NewClient("passthrough:///proxy", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return l.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	client := proxypb.NewProxyClient(conn)
	user := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer user", "x-device-id", "device")
	agent := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer agent", "x-device-id", "device")
	if _, err := client.ListRules(t.Context(), &proxypb.Empty{}); status.Code(err) != codes.Unauthenticated {
		t.Fatal(err)
	}
	id := &proxypb.RuleKey{Action: "mem.search"}
	if _, err := client.DeleteRule(agent, id); status.Code(err) != codes.PermissionDenied {
		t.Fatal(err)
	}
	r := &proxypb.Rule{Action: id.Action, Target: "mem", Method: "POST", Path: "/v1/search", AllowAgent: true}
	if _, err := client.CreateRule(user, r); err != nil {
		t.Fatal(err)
	}
	query := &proxypb.ResolveRequest{Target: "mem", Method: "POST", Path: "/v1/search"}
	want := func(code int32) {
		t.Helper()
		got, err := client.Resolve(agent, query)
		if err != nil || got.Code != code || (code == 0 && (got.IdentityType != "agent" || got.Upstream != "http://localhost:8080")) || (code != 0 && got.Upstream != "") {
			t.Fatalf("期望 %d，实际 %v %v", code, got, err)
		}
	}
	want(200003)
	if _, err := client.SetRuleEnabled(user, &proxypb.EnabledRequest{Action: id.Action, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	want(0)
	if _, err := client.Resolve(user, query); status.Code(err) != codes.PermissionDenied {
		t.Fatal(err)
	}
	query.Websocket = true
	want(200006)
	query.Websocket = false
	got, err := client.GetRule(user, id)
	if err != nil || got.Protocol != "http" {
		t.Fatal(got, err)
	}
	got.Path = "/v2/search"
	if _, err := client.UpdateRule(user, got); err != nil {
		t.Fatal(err)
	}
	want(200002)
	query.Path = got.Path
	want(0)
	if _, err := client.DeleteRule(user, id); err != nil {
		t.Fatal(err)
	}
	want(200002)
	query.Target = "missing"
	want(200001)
}
