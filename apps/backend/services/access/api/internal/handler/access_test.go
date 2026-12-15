package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/access/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/access"

	"github.com/zeromicro/go-zero/core/breaker"
	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/rest/router"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const validLogin = `{"username":"alice","password":" test ","device_id":"550e8400-e29b-41d4-a716-446655440000","local_agent":true}`

type loginClient struct {
	access.Access
	login func(*access.LoginRequest) (*access.LoginResponse, error)
}

func (c loginClient) Login(_ context.Context, in *access.LoginRequest, _ ...grpc.CallOption) (*access.LoginResponse, error) {
	return c.login(in)
}

func TestFirstLoginHandler(t *testing.T) {
	common.RegisterHTTP()
	for _, body := range []string{
		`{"username":"alice","password":"test","device_name":"工作电脑","local_agent":false}`,
		`{"username":"alice","password":"test","device_id":"","device_name":"工作电脑","local_agent":false}`,
	} {
		client := loginClient{login: func(in *access.LoginRequest) (*access.LoginResponse, error) {
			if in.DeviceId != "" || in.GetDeviceName() != "工作电脑" || in.LocalAgent == nil || in.GetLocalAgent() {
				t.Fatal("首次登录应透传名称且不分配设备 ID")
			}
			return &access.LoginResponse{Data: &access.LoginResult{DeviceId: "550e8400-e29b-41d4-a716-446655440000", AccessKey: "new-key", AllowControl: true, LocalAgent: false}}, nil
		}}
		req := httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		LoginHandler(&svc.ServiceContext{Access: client})(w, req)
		var res struct {
			Code int             `json:"code"`
			Data json.RawMessage `json:"data"`
		}
		wantData := `{"device_id":"550e8400-e29b-41d4-a716-446655440000","access_key":"new-key","allow_control":true,"local_agent":false}`
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.Code != 0 || string(res.Data) != wantData {
			t.Fatalf("首次登录未返回设备 ID 和凭据：%s", w.Body.String())
		}
	}
}

func TestLoginHandler(t *testing.T) {
	common.RegisterHTTP()
	for _, tc := range []struct {
		name    string
		body    string
		call    bool
		rpcCode int32
		rpcErr  error
		want    int32
	}{
		{"成功", validLogin, true, 0, nil, 0},
		{"大写 UUID", strings.Replace(validLogin, "e29b", "E29B", 1), true, 0, nil, 0},
		{"JSON 错误", `{"password":"private",`, false, 0, nil, 100003},
		{"字段类型错误", strings.Replace(validLogin, `"alice"`, `true`, 1), false, 0, nil, 100003},
		{"空白用户名", strings.Replace(validLogin, "alice", "  ", 1), false, 0, nil, 100002},
		{"用户名过长", strings.Replace(validLogin, "alice", strings.Repeat("名", 65), 1), false, 0, nil, 100001},
		{"空密码", strings.Replace(validLogin, " test ", "", 1), false, 0, nil, 100002},
		{"UUID 变体错误", strings.Replace(validLogin, "a716", "0716", 1), false, 0, nil, 100001},
		{"缺少 local_agent", `{"username":"alice","password":"test"}`, false, 0, nil, 100002},
		{"非 UUID v4", strings.Replace(validLogin, "41d4", "11d4", 1), false, 0, nil, 100001},
		{"账号错误", validLogin, true, 100006, nil, 100006},
		{"熔断", validLogin, true, 0, breaker.ErrServiceUnavailable, 900002},
		{"不可用", validLogin, true, 0, status.Error(codes.Unavailable, "internal"), 900002},
		{"超时", validLogin, true, 0, status.Error(codes.DeadlineExceeded, "internal"), 900003},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := loginClient{login: func(in *access.LoginRequest) (*access.LoginResponse, error) {
				if !tc.call || in.Username != "alice" || in.Password != " test " || in.DeviceId != "550e8400-e29b-41d4-a716-446655440000" || in.LocalAgent == nil || !in.GetLocalAgent() {
					t.Fatal("传给 RPC 的参数或调用时机错误")
				}
				if tc.rpcErr != nil {
					return nil, tc.rpcErr
				}
				if tc.rpcCode != 0 {
					return &access.LoginResponse{Code: tc.rpcCode, Message: "账号或密码错误"}, nil
				}
				return &access.LoginResponse{Message: "success", Data: &access.LoginResult{DeviceId: in.DeviceId, AccessKey: "new-key", AllowControl: true, LocalAgent: true}}, nil
			}}
			req := httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			LoginHandler(&svc.ServiceContext{Access: client})(w, req)
			var body struct {
				Code    int32           `json:"code"`
				Message string          `json:"message"`
				Data    json.RawMessage `json:"data"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			wantData := "null"
			if tc.want == 0 {
				wantData = `{"device_id":"550e8400-e29b-41d4-a716-446655440000","access_key":"new-key","allow_control":true,"local_agent":true}`
			}
			if w.Code != 200 || body.Code != tc.want || body.Message == "" || strings.Contains(w.Body.String(), "private") || strings.Contains(w.Body.String(), "internal") || string(body.Data) != wantData {
				t.Fatalf("HTTP %d: %s", w.Code, w.Body.String())
			}
		})
	}
}

type listLoginsClient struct{ access.Access }

func (listLoginsClient) ListLogins(ctx context.Context, _ *access.ListLoginsRequest, _ ...grpc.CallOption) (*access.LoginListResponse, error) {
	md, _ := metadata.FromOutgoingContext(ctx)
	if len(md.Get("authorization")) != 1 {
		return nil, status.Error(codes.Unauthenticated, "invalid")
	}
	return &access.LoginListResponse{Message: "success", Data: &access.LoginList{Items: []*access.LoginInfo{
		{DeviceId: "device", IsCurrent: true, AllowControl: true, LocalAgent: true},
		{DeviceId: "other", AllowControl: false, LocalAgent: true},
	}}}, nil
}

func TestListLoginsHandler(t *testing.T) {
	common.RegisterHTTP()
	h := common.ForwardAuth(ListLoginsHandler(&svc.ServiceContext{Access: listLoginsClient{}}))
	req := httptest.NewRequest(http.MethodGet, "/auth/logins", nil)
	req.Header.Set("Authorization", "Bearer current")
	req.Header.Set("X-Device-ID", "550e8400-e29b-41d4-a716-446655440000")
	w := httptest.NewRecorder()
	h(w, req)
	var body struct {
		Code int32 `json:"code"`
		Data struct {
			Items []map[string]any `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != 200 || body.Code != 0 || len(body.Data.Items) != 2 {
		t.Fatal(w.Body.String())
	}
	for i, id := range []string{"device", "other"} {
		item := body.Data.Items[i]
		if len(item) != 4 || item["device_id"] != id || item["is_current"] != (i == 0) || item["local_agent"] != true || item["allow_control"] != (i == 0) {
			t.Fatalf("登录列表返回字段错误：%v", item)
		}
	}
}

type revokeLoginClient struct{ access.Access }

func (revokeLoginClient) RevokeLogin(ctx context.Context, req *access.RevokeLoginRequest, _ ...grpc.CallOption) (*access.EmptyResponse, error) {
	md, _ := metadata.FromOutgoingContext(ctx)
	if strings.Join(md.Get("x-device-id"), ",") != "550e8400-e29b-41d4-a716-446655440000" || strings.Join(md.Get("authorization"), ",") != "Bearer current" {
		return nil, status.Error(codes.Unauthenticated, "invalid")
	}
	if req.DeviceId != "ad42d74e-ab98-44e9-9f82-1d91b7cbccb7" {
		return nil, status.Error(codes.InvalidArgument, "unexpected target")
	}
	return &access.EmptyResponse{Message: "success"}, nil
}

func TestRevokeLoginHandler(t *testing.T) {
	common.RegisterHTTP()
	server := rest.MustNewServer(rest.RestConf{})
	RegisterHandlers(server, &svc.ServiceContext{Access: revokeLoginClient{}, ForwardAuth: common.ForwardAuth})
	h := router.NewRouter()
	for _, route := range server.Routes() {
		if err := h.Handle(route.Method, route.Path, route.Handler); err != nil {
			t.Fatal(err)
		}
	}
	const target = "ad42d74e-ab98-44e9-9f82-1d91b7cbccb7"
	for _, tc := range []struct {
		device string
		code   int32
	}{{target, 0}, {"bad-device", 100001}} {
		req := httptest.NewRequest(http.MethodDelete, "/auth/logins/"+tc.device, nil)
		req.Header.Set("Authorization", "Bearer current")
		req.Header.Set("X-Device-ID", "550e8400-e29b-41d4-a716-446655440000")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var resp struct {
			Code int32           `json:"code"`
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || w.Code != http.StatusOK || resp.Code != tc.code || string(resp.Data) != "null" {
			t.Fatalf("撤销响应错误：HTTP %d %s", w.Code, w.Body.String())
		}
	}
}

type logoutClient struct{ access.Access }

func (logoutClient) Logout(ctx context.Context, _ *access.LogoutRequest, _ ...grpc.CallOption) (*access.EmptyResponse, error) {
	md, _ := metadata.FromOutgoingContext(ctx)
	if strings.Join(md.Get("authorization"), ",") == "Bearer expired" {
		return nil, status.Error(codes.Unauthenticated, "登录态已过期")
	}
	if strings.Join(md.Get("authorization"), ",") != "Bearer current" || strings.Join(md.Get("x-device-id"), ",") != "550e8400-e29b-41d4-a716-446655440000" {
		return nil, status.Error(codes.Unauthenticated, "invalid")
	}
	return &access.EmptyResponse{Message: "success"}, nil
}

func TestLogoutHandler(t *testing.T) {
	common.RegisterHTTP()
	h := common.ForwardAuth(LogoutHandler(&svc.ServiceContext{Access: logoutClient{}}))
	for _, tc := range []struct {
		key     string
		code    int32
		message string
	}{
		{"current", 0, "success"},
		{"expired", 100006, "登录态已过期"},
		{"wrong", 100006, "未认证或凭据无效"},
	} {
		req := httptest.NewRequest(http.MethodPost, "/auth/logout", nil)
		req.Header.Set("Authorization", "Bearer "+tc.key)
		req.Header.Set("X-Device-ID", "550e8400-e29b-41d4-a716-446655440000")
		w := httptest.NewRecorder()
		h(w, req)
		var resp struct {
			Code    int32           `json:"code"`
			Message string          `json:"message"`
			Data    json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || w.Code != http.StatusOK || resp.Code != tc.code || resp.Message != tc.message || string(resp.Data) != "null" {
			t.Fatalf("退出响应错误：HTTP %d %s", w.Code, w.Body.String())
		}
	}
}
