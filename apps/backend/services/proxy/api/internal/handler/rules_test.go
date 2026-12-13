package handler

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/proxy/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/proxy"
	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/rest/router"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type ruleClient struct {
	proxy.Proxy
	current *proxy.Rule
}

func (c *ruleClient) CreateRule(ctx context.Context, in *proxy.Rule, _ ...grpc.CallOption) (*proxy.Empty, error) {
	md, _ := metadata.FromOutgoingContext(ctx)
	if len(md.Get("authorization")) != 1 || len(md.Get("x-device-id")) != 1 {
		return nil, status.Error(codes.Unauthenticated, "未认证")
	}
	c.current = in
	return &proxy.Empty{}, nil
}
func (c *ruleClient) UpdateRule(ctx context.Context, in *proxy.Rule, _ ...grpc.CallOption) (*proxy.Empty, error) {
	return c.CreateRule(ctx, in)
}
func (c *ruleClient) SetRuleEnabled(_ context.Context, in *proxy.EnabledRequest, _ ...grpc.CallOption) (*proxy.Empty, error) {
	c.current.Enabled = in.Enabled
	return &proxy.Empty{}, nil
}
func (c *ruleClient) ListRules(context.Context, *proxy.Empty, ...grpc.CallOption) (*proxy.RuleList, error) {
	return &proxy.RuleList{Items: []*proxy.Rule{c.current}}, nil
}
func (c *ruleClient) GetRule(_ context.Context, in *proxy.RuleKey, _ ...grpc.CallOption) (*proxy.Rule, error) {
	if c.current == nil || c.current.Action != in.Action {
		return nil, status.Error(codes.NotFound, "未注册")
	}
	return c.current, nil
}
func (c *ruleClient) DeleteRule(context.Context, *proxy.RuleKey, ...grpc.CallOption) (*proxy.Empty, error) {
	c.current = nil
	return &proxy.Empty{}, nil
}

func TestRulesAPI(t *testing.T) {
	httpx.SetErrorHandler(ErrorResponse)
	c := &ruleClient{}
	s := rest.MustNewServer(rest.RestConf{})
	RegisterHandlers(s, &svc.ServiceContext{ForwardAuth: common.ForwardAuth, Proxy: c})
	router := router.NewRouter()
	for _, r := range s.Routes() {
		if err := router.Handle(r.Method, r.Path, r.Handler); err != nil {
			t.Fatal(err)
		}
	}
	const base = "/proxy/rules"
	const action = base + "/mem.search"
	const body = `{"action":"mem.search","target":"mem","method":"POST","path":"/v1/search","allow_agent":true}`
	for _, tc := range []struct {
		method, path, body, kind string
		status                   int
		want                     string
	}{
		{"POST", base, body, "", 401, `"code":200004`},
		{"POST", base, body, "user", 200, `"code":0`},
		{"GET", base, "", "user", 200, `"allow_agent":true`},
		{"PUT", action, `{"target":"mem","method":"POST","path":"/v2/search"}`, "user", 200, `"code":0`},
		{"GET", action, "", "user", 200, `"path":"/v2/search"`},
		{"PATCH", action + "/enabled", `{}`, "user", 400, `"code":200011`},
		{"PATCH", action + "/enabled", `{"enabled":true}`, "user", 200, `"code":0`},
		{"GET", action, "", "user", 200, `"enabled":true`},
		{"DELETE", action, "", "user", 200, `"code":0`},
		{"GET", action, "", "user", 404, `"code":200002`},
	} {
		r := request(tc.method, tc.path, tc.kind, tc.body)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.want) {
			t.Fatalf("%s %s: %d %s", tc.method, tc.path, w.Code, w.Body.String())
		}
	}
}
