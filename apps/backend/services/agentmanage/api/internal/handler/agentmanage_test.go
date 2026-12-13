package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/access"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/api/internal/svc"
	am "github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/agentmanage"

	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/rest/router"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const id = "550e8400-e29b-41d4-a716-446655440000"

type auth struct {
	access.Access
	fail           bool
	invalidateCode int32
	calls          int
}

func (a *auth) GetIdentity(ctx context.Context, _ *access.GetIdentityRequest, _ ...grpc.CallOption) (*access.GetIdentityResponse, error) {
	md, _ := metadata.FromOutgoingContext(ctx)
	if len(md.Get("authorization")) != 1 || len(md.Get("x-device-id")) != 1 {
		return nil, status.Error(codes.Unauthenticated, "未登录")
	}
	return &access.GetIdentityResponse{IdentityType: strings.TrimPrefix(md.Get("authorization")[0], "Bearer ")}, nil
}

func (a *auth) InvalidateAgentLogin(ctx context.Context, r *access.InvalidateAgentLoginRequest, _ ...grpc.CallOption) (*access.EmptyResponse, error) {
	a.calls++
	md, _ := metadata.FromOutgoingContext(ctx)
	if a.fail || len(md.Get("authorization")) != 0 || len(md.Get("x-service-key")) != 1 || md.Get("x-service-key")[0] != "manager" || r.DeviceId != id {
		return nil, status.Error(codes.Unavailable, "不可用")
	}
	return &access.EmptyResponse{Code: a.invalidateCode}, nil
}

func TestEnableInvalidationError(t *testing.T) {
	for _, code := range []int32{900003, 900004} {
		m := &manager{}
		h := routes(t, &auth{invalidateCode: code}, m)
		call(t, h, "PATCH", "/agents/"+id+"/enabled", "user", `{"enabled":true}`, int(code))
		if m.enabled {
			t.Fatal("登录态清理失败不能启用实例")
		}
		call(t, h, "PATCH", "/agents/"+id+"/enabled", "user", `{"enabled":false}`, 300002)
	}
}

type manager struct {
	am.AgentManage
	enabled bool
	deleted int
}

func (m *manager) ListAgents(context.Context, *am.Empty, ...grpc.CallOption) (*am.AgentList, error) {
	return &am.AgentList{Items: []*am.Agent{{DeviceId: id, Name: "实例"}}}, nil
}

func (m *manager) Pair(context.Context, *am.PairRequest, ...grpc.CallOption) (*am.PairResult, error) {
	return &am.PairResult{AgentKey: "private-key"}, nil
}

func (m *manager) GetAgent(context.Context, *am.AgentRequest, ...grpc.CallOption) (*am.Agent, error) {
	return &am.Agent{Enabled: m.enabled}, nil
}

func (m *manager) SetAgentEnabled(_ context.Context, r *am.EnabledRequest, _ ...grpc.CallOption) (*am.Empty, error) {
	m.enabled = r.GetEnabled()
	return &am.Empty{}, nil
}

func (m *manager) UnpairAgent(context.Context, *am.AgentRequest, ...grpc.CallOption) (*am.Empty, error) {
	m.deleted++
	return &am.Empty{}, nil
}

func routes(t *testing.T, a *auth, m *manager) http.Handler {
	t.Helper()
	common.RegisterHTTP()
	s := rest.MustNewServer(rest.RestConf{})
	RegisterHandlers(s, &svc.ServiceContext{Access: a, Manager: m, ManagerKey: "manager", ForwardAuth: common.ForwardAuth})
	r := router.NewRouter()
	for _, rt := range s.Routes() {
		if err := r.Handle(rt.Method, rt.Path, rt.Handler); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func call(t *testing.T, h http.Handler, method, path, kind, body string, want int) {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if kind != "" {
		r.Header.Set("Authorization", "Bearer "+kind)
		r.Header.Set("X-Device-ID", id)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var data struct {
		Code *int
		Data any
	}
	if json.Unmarshal(w.Body.Bytes(), &data) != nil || data.Code == nil || *data.Code != want || w.Code != 200 || want != 0 && data.Data != nil {
		t.Fatalf("%s %s 期望 %d，实际 %s", method, path, want, w.Body.String())
	}
}

func TestManageAsUser(t *testing.T) {
	h := routes(t, &auth{}, &manager{})
	call(t, h, "GET", "/agents", "user", "", 0)
	call(t, h, "GET", "/agents", "agent", "", 100007)
	call(t, h, "GET", "/agents", "", "", 100006)
	call(t, h, "GET", "/agents/bad", "user", "", 100001)
}

func TestRevocationRetry(t *testing.T) {
	a, m := &auth{fail: true}, &manager{enabled: true}
	h := routes(t, a, m)
	path := "/agents/" + id + "/enabled"
	call(t, h, "POST", "/agent/pair", "", `{"device_id":"`+id+`","pair_key":"one","name":"实例","endpoint":"http://agent"}`, 300002)
	call(t, h, "PATCH", path, "user", `{"enabled":false}`, 300002)
	if m.enabled {
		t.Fatal("未禁用")
	}
	call(t, h, "PATCH", path, "user", `{"enabled":true}`, 900002)
	if m.enabled {
		t.Fatal("未确认清理不能启用")
	}
	a.fail = false
	call(t, h, "PATCH", path, "user", `{"enabled":false}`, 0)
	call(t, h, "PATCH", path, "user", `{"enabled":true}`, 0)
	if !m.enabled || a.calls != 5 {
		t.Fatal("未重新清理")
	}
	a.fail = true
	call(t, h, "DELETE", "/agents/"+id, "user", "", 300002)
	if m.deleted != 1 {
		t.Fatal("不能自动重放删除")
	}
}

func (m *manager) IssuePairKey(context.Context, *am.Empty, ...grpc.CallOption) (*am.PairKey, error) {
	return nil, status.Error(codes.Internal, "存储错误")
}

func TestPairStorageCode(t *testing.T) {
	call(t, routes(t, &auth{}, &manager{}), "POST", "/agent/pair-key", "user", "", 900004)
}

type enabling struct {
	am.AgentManage
	ready   atomic.Bool
	first   atomic.Bool
	release chan struct{}
}

func (m *enabling) GetAgent(context.Context, *am.AgentRequest, ...grpc.CallOption) (*am.Agent, error) {
	enabled := m.ready.Load()
	if !m.first.Swap(true) {
		<-m.release
	}
	return &am.Agent{Enabled: enabled}, nil
}

func (m *enabling) SetAgentEnabled(context.Context, *am.EnabledRequest, ...grpc.CallOption) (*am.Empty, error) {
	m.ready.Store(true)
	return &am.Empty{}, nil
}

func TestConcurrentEnable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, m := &auth{}, &enabling{release: make(chan struct{})}
		common.RegisterHTTP()
		h := common.ForwardAuth(SetAgentEnabledHandler(&svc.ServiceContext{Access: a, Manager: m, ManagerKey: "manager"}))
		r := router.NewRouter()
		if err := r.Handle("PATCH", "/agents/:device_id/enabled", h); err != nil {
			t.Fatal(err)
		}
		enable := func() { call(t, r, "PATCH", "/agents/"+id+"/enabled", "user", `{"enabled":true}`, 0) }
		go enable()
		synctest.Wait()
		// 第二次请求会阻塞在互斥锁，synctest.Wait 不能把锁等待视为静止。
		started := make(chan struct{})
		go func() {
			close(started)
			enable()
		}()
		<-started
		close(m.release)
		synctest.Wait()
		if a.calls != 1 {
			t.Fatalf("重复启用重复清理了 %d 次", a.calls)
		}
	})
}
