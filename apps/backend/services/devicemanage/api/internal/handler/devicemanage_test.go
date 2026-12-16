package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/access"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/api/internal/svc"
	dm "github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanage"

	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/rest/router"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const id = "550e8400-e29b-41d4-a716-446655440000"

type auth struct{ access.Access }

func (a *auth) CheckLogin(ctx context.Context, _ *access.CheckLoginRequest, _ ...grpc.CallOption) (*access.CheckLoginResponse, error) {
	md, _ := metadata.FromOutgoingContext(ctx)
	if len(md.Get("authorization")) != 1 || len(md.Get("x-device-id")) != 1 {
		return nil, status.Error(codes.Unauthenticated, "未登录")
	}
	switch md.Get("authorization")[0] {
	case "Bearer user":
		return &access.CheckLoginResponse{AllowControl: true, LocalAgent: true}, nil
	case "Bearer blocked":
		return &access.CheckLoginResponse{AllowControl: false, LocalAgent: true}, nil
	default:
		return nil, status.Error(codes.Unauthenticated, "登录态无效")
	}
}

type manager struct {
	dm.DeviceManage
	permissions *dm.UpdatePermissionsRequest
}

func (m *manager) ListDevices(context.Context, *dm.Empty, ...grpc.CallOption) (*dm.DeviceList, error) {
	return &dm.DeviceList{Items: []*dm.Device{{DeviceId: id, DeviceName: "电脑", AllowControl: true}}}, nil
}

func (m *manager) GetDevice(_ context.Context, req *dm.DeviceRequest, _ ...grpc.CallOption) (*dm.Device, error) {
	if req.DeviceId != id {
		return nil, status.Error(codes.NotFound, "设备不存在")
	}
	return &dm.Device{DeviceId: id, DeviceName: "电脑", AllowControl: true, LocalAgent: true, UserLastLoginAt: "2026-12-15T08:00:00Z"}, nil
}

func (m *manager) UpdateDevice(_ context.Context, req *dm.UpdateRequest, _ ...grpc.CallOption) (*dm.Empty, error) {
	if req.DeviceId != id || req.DeviceName != "新名称" {
		return nil, status.Error(codes.InvalidArgument, "设备或名称错误")
	}
	return &dm.Empty{}, nil
}

func (m *manager) UpdatePermissions(_ context.Context, req *dm.UpdatePermissionsRequest, _ ...grpc.CallOption) (*dm.Empty, error) {
	m.permissions = req
	return &dm.Empty{}, nil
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

func call(t *testing.T, h http.Handler, method, path, kind, body string, want int) any {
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
	return data.Data
}

func TestManageAsUser(t *testing.T) {
	h := routes(t, &auth{}, &manager{})
	list := call(t, h, "GET", "/devices", "user", "", 0).(map[string]any)
	items := list["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["allow_control"] != true || items[0].(map[string]any)["local_agent"] != false {
		t.Fatalf("设备权限字段不符：%v", items)
	}
	call(t, h, "GET", "/devices", "invalid", "", 100006)
	call(t, h, "GET", "/devices", "blocked", "", 100007)
	call(t, h, "GET", "/devices", "", "", 100006)
	call(t, h, "GET", "/devices/bad", "user", "", 100001)
}

func TestDeviceDetailRenameAndPermissions(t *testing.T) {
	m := new(manager)
	h := routes(t, &auth{}, m)
	path := "/devices/" + id
	device := call(t, h, "GET", path, "user", "", 0).(map[string]any)
	if device["device_id"] != id || device["device_name"] != "电脑" || device["allow_control"] != true || device["local_agent"] != true || device["user_last_login_at"] != "2026-12-15T08:00:00Z" {
		t.Fatalf("设备详情不符：%v", device)
	}
	call(t, h, "GET", "/devices/550e8400-e29b-41d4-a716-446655440001", "user", "", 300001)
	call(t, h, "PUT", path, "user", `{"device_name":"新名称"}`, 0)
	call(t, h, "PUT", path, "user", `{"device_name":"  "}`, 100002)
	call(t, h, "PUT", path, "", `{"device_name":"新名称"}`, 100006)
	call(t, h, "PUT", path+"/permissions", "user", `{"allow_control":false,"local_agent":true}`, 0)
	if m.permissions == nil || m.permissions.DeviceId != id || m.permissions.AllowControl || !m.permissions.LocalAgent {
		t.Fatalf("权限更新参数错误：%v", m.permissions)
	}
	call(t, h, "PUT", path+"/permissions", "user", `{"allow_control":false}`, 100002)
	call(t, h, "PUT", path+"/permissions", "blocked", `{"allow_control":true,"local_agent":true}`, 100007)
}

func TestPairRoutesRemoved(t *testing.T) {
	h := routes(t, &auth{}, &manager{})
	for _, tc := range []struct{ method, path string }{
		{"POST", "/device/pair-code"}, {"POST", "/device/pair"}, {"DELETE", "/devices/" + id + "/pair"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusNotFound {
			t.Fatalf("旧配对路由 %s %s 应返回 404，实际 %d", tc.method, tc.path, w.Code)
		}
	}
}
