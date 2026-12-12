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
	"github.com/zeromicro/go-zero/rest/pathvar"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const validLogin = `{"username":"alice","password":" test ","device_id":"550e8400-e29b-41d4-a716-446655440000"}`

type loginClient struct {
	access.Access
	login func(*access.LoginRequest) (*access.LoginResponse, error)
}

func (c loginClient) Login(_ context.Context, in *access.LoginRequest, _ ...grpc.CallOption) (*access.LoginResponse, error) {
	return c.login(in)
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
		{"缺少字段", `{"username":"alice"}`, false, 0, nil, 100002},
		{"非 UUID v4", strings.Replace(validLogin, "41d4", "11d4", 1), false, 0, nil, 100001},
		{"账号错误", validLogin, true, 100006, nil, 100006},
		{"熔断", validLogin, true, 0, breaker.ErrServiceUnavailable, 900002},
		{"不可用", validLogin, true, 0, status.Error(codes.Unavailable, "internal"), 900002},
		{"超时", validLogin, true, 0, status.Error(codes.DeadlineExceeded, "internal"), 900003},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := loginClient{login: func(in *access.LoginRequest) (*access.LoginResponse, error) {
				if !tc.call || in.Username != "alice" || in.Password != " test " || in.DeviceId != "550e8400-e29b-41d4-a716-446655440000" {
					t.Fatal("传给 RPC 的参数或调用时机错误")
				}
				if tc.rpcErr != nil {
					return nil, tc.rpcErr
				}
				if tc.rpcCode != 0 {
					return &access.LoginResponse{Code: tc.rpcCode, Message: "账号或密码错误"}, nil
				}
				return &access.LoginResponse{Message: "success", Data: &access.LoginResult{AccessKey: "new-key"}}, nil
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
				wantData = `{"access_key":"new-key"}`
			}
			if w.Code != 200 || body.Code != tc.want || body.Message == "" || strings.Contains(w.Body.String(), "private") || strings.Contains(w.Body.String(), "internal") || string(body.Data) != wantData {
				t.Fatalf("HTTP %d: %s", w.Code, w.Body.String())
			}
		})
	}
}

type pairClient struct{ access.Access }

func (pairClient) Pair(_ context.Context, req *access.PairRequest, _ ...grpc.CallOption) (*access.LoginResponse, error) {
	if req.DeviceId != "550e8400-e29b-41d4-a716-446655440000" || req.PairKey != "valid" {
		return &access.LoginResponse{Code: 100006, Message: "配对密钥无效或已过期"}, nil
	}
	return &access.LoginResponse{Message: "success", Data: &access.LoginResult{AccessKey: "agent-key"}}, nil
}

func TestPairHandler(t *testing.T) {
	common.RegisterHTTP()
	h := PairHandler(&svc.ServiceContext{Access: pairClient{}})
	for _, tc := range []struct {
		body string
		code int32
		data string
	}{
		{`{"pair_key":"valid","device_id":"550E8400-E29B-41D4-A716-446655440000"}`, 0, `{"access_key":"agent-key"}`},
		{`{"pair_key":"expired","device_id":"550e8400-e29b-41d4-a716-446655440000"}`, 100006, `null`},
		{`{"pair_key":"valid","device_id":"bad"}`, 100001, `null`},
		{`{"device_id":"550e8400-e29b-41d4-a716-446655440000"}`, 100002, `null`},
	} {
		req := httptest.NewRequest(http.MethodPost, "/auth/pair", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h(w, req)
		var resp struct {
			Code int32           `json:"code"`
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || w.Code != 200 || resp.Code != tc.code || string(resp.Data) != tc.data {
			t.Fatalf("期望业务码 %d，收到 HTTP %d: %s", tc.code, w.Code, w.Body.String())
		}
	}
}

type listLoginsClient struct{ access.Access }

func (listLoginsClient) ListLogins(ctx context.Context, _ *access.ListLoginsRequest, _ ...grpc.CallOption) (*access.LoginListResponse, error) {
	md, _ := metadata.FromOutgoingContext(ctx)
	if len(md.Get("authorization")) != 1 {
		return nil, status.Error(codes.Unauthenticated, "invalid")
	}
	return &access.LoginListResponse{Message: "success", Data: &access.LoginList{Items: []*access.LoginInfo{
		{IdentityType: "user", DeviceId: "device", IsCurrent: true},
		{IdentityType: "agent", DeviceId: "device"},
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
	for i, kind := range []string{"user", "agent"} {
		item := body.Data.Items[i]
		if len(item) != 3 || item["identity_type"] != kind || item["device_id"] != "device" || item["is_current"] != (i == 0) {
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
	if req.IdentityType != "agent" || req.DeviceId != "ad42d74e-ab98-44e9-9f82-1d91b7cbccb7" {
		return nil, status.Error(codes.InvalidArgument, "unexpected target")
	}
	return &access.EmptyResponse{Message: "success"}, nil
}

func TestRevokeLoginHandler(t *testing.T) {
	common.RegisterHTTP()
	h := common.ForwardAuth(RevokeLoginHandler(&svc.ServiceContext{Access: revokeLoginClient{}}))
	const target = "ad42d74e-ab98-44e9-9f82-1d91b7cbccb7"
	for _, tc := range []struct {
		kind, device string
		code         int32
	}{{"agent", target, 0}, {"unknown", target, 100001}, {"user", "bad-device", 100001}} {
		req := httptest.NewRequest(http.MethodDelete, "/auth/logins/"+tc.kind+"/"+tc.device, nil)
		req = pathvar.WithVars(req, map[string]string{"identity_type": tc.kind, "device_id": tc.device})
		req.Header.Set("Authorization", "Bearer current")
		req.Header.Set("X-Device-ID", "550e8400-e29b-41d4-a716-446655440000")
		w := httptest.NewRecorder()
		h(w, req)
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
	if strings.Join(md.Get("authorization"), ",") != "Bearer current" || strings.Join(md.Get("x-device-id"), ",") != "550e8400-e29b-41d4-a716-446655440000" {
		return nil, status.Error(codes.Unauthenticated, "invalid")
	}
	return &access.EmptyResponse{Message: "success"}, nil
}

func TestLogoutHandler(t *testing.T) {
	common.RegisterHTTP()
	h := common.ForwardAuth(LogoutHandler(&svc.ServiceContext{Access: logoutClient{}}))
	for _, tc := range []struct {
		key  string
		code int32
	}{{"current", 0}, {"expired", 100006}} {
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
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || w.Code != http.StatusOK || resp.Code != tc.code || resp.Message == "" || string(resp.Data) != "null" {
			t.Fatalf("退出响应错误：HTTP %d %s", w.Code, w.Body.String())
		}
	}
}

type pairKeyClient struct{ access.Access }

func (pairKeyClient) IssuePairKey(ctx context.Context, _ *access.IssuePairKeyRequest, _ ...grpc.CallOption) (*access.PairKeyResponse, error) {
	md, _ := metadata.FromOutgoingContext(ctx)
	if strings.Join(md.Get("authorization"), ",") != "Bearer example" || strings.Join(md.Get("x-device-id"), ",") != "550e8400-e29b-41d4-a716-446655440000" || len(md.Get("identity_type")) != 0 {
		return nil, status.Error(codes.Unauthenticated, "invalid")
	}
	return &access.PairKeyResponse{Message: "success", Data: &access.PairKey{PairKey: "pair", ExpiresIn: 300}}, nil
}

func TestIssuePairKeyForwardAuth(t *testing.T) {
	common.RegisterHTTP()
	h := common.ForwardAuth(IssuePairKeyHandler(&svc.ServiceContext{Access: pairKeyClient{}}))
	for _, authorized := range []bool{false, true} {
		req := httptest.NewRequest(http.MethodPost, "/auth/pair-key", nil)
		req.Header.Set("identity_type", "user")
		if authorized {
			req.Header.Set("Authorization", "Bearer example")
			req.Header.Set("X-Device-ID", "550e8400-e29b-41d4-a716-446655440000")
		}
		w := httptest.NewRecorder()
		h(w, req)
		var body struct {
			Code int32           `json:"code"`
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != 200 {
			t.Fatalf("HTTP %d: %s", w.Code, w.Body.String())
		}
		if authorized {
			if body.Code != 0 || string(body.Data) != `{"pair_key":"pair","expires_in":300}` {
				t.Fatal(w.Body.String())
			}
		} else if body.Code != 100006 || string(body.Data) != "null" {
			t.Fatal(w.Body.String())
		}
	}
}
