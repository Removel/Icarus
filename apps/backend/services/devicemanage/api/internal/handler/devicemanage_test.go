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

type auth struct {
	access.Access
}

func (a *auth) CheckLogin(ctx context.Context, _ *access.CheckLoginRequest, _ ...grpc.CallOption) (*access.CheckLoginResponse, error) {
	md, _ := metadata.FromOutgoingContext(ctx)
	if len(md.Get("authorization")) != 1 || len(md.Get("x-device-id")) != 1 {
		return nil, status.Error(codes.Unauthenticated, "未登录")
	}
	if md.Get("authorization")[0] != "Bearer user" {
		return nil, status.Error(codes.Unauthenticated, "登录态无效")
	}
	return &access.CheckLoginResponse{}, nil
}

type manager struct {
	dm.DeviceManage
	issueErr error
}

func (m *manager) ListDevices(context.Context, *dm.Empty, ...grpc.CallOption) (*dm.DeviceList, error) {
	return &dm.DeviceList{Items: []*dm.Device{{DeviceId: id, DeviceName: "电脑"}}}, nil
}

func (m *manager) GetDevice(_ context.Context, req *dm.DeviceRequest, _ ...grpc.CallOption) (*dm.Device, error) {
	if req.DeviceId != id {
		return nil, status.Error(codes.NotFound, "设备不存在")
	}
	return &dm.Device{DeviceId: id, DeviceName: "电脑", ServicePaired: true, UserLastLoginAt: "2026-12-15T08:00:00Z"}, nil
}

func (m *manager) UpdateDevice(_ context.Context, req *dm.UpdateRequest, _ ...grpc.CallOption) (*dm.Empty, error) {
	if req.DeviceId != id || req.DeviceName != "新名称" {
		return nil, status.Error(codes.InvalidArgument, "设备或名称错误")
	}
	return &dm.Empty{}, nil
}

func (m *manager) Pair(_ context.Context, req *dm.PairRequest, _ ...grpc.CallOption) (*dm.PairResult, error) {
	if req.PairCode != "012345" {
		return nil, status.Error(codes.Unauthenticated, "配对码错误")
	}
	if req.DeviceId == id {
		return nil, status.Error(codes.AlreadyExists, "设备已配对")
	}
	if req.DeviceName != "电脑" {
		return nil, status.Error(codes.InvalidArgument, "设备名称错误")
	}
	return &dm.PairResult{DeviceId: id}, nil
}

func TestAlreadyPairedResponse(t *testing.T) {
	h := routes(t, &auth{}, &manager{})
	req := httptest.NewRequest("POST", "/device/pair", strings.NewReader(`{"pair_code":"012345","device_id":"`+id+`"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	var res struct {
		Code    int
		Message string
		Data    json.RawMessage
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || w.Code != 200 || res.Code != 300002 || res.Message != "设备已配对" || string(res.Data) != "null" {
		t.Fatalf("重复配对响应不符：%s", w.Body.String())
	}
}

func (m *manager) UnpairDevice(context.Context, *dm.DeviceRequest, ...grpc.CallOption) (*dm.Empty, error) {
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
	if len(items) != 1 || items[0].(map[string]any)["service_paired"] != false {
		t.Fatalf("未配对设备也应在列表中：%v", items)
	}
	call(t, h, "GET", "/devices", "invalid", "", 100006)
	call(t, h, "GET", "/devices", "", "", 100006)
	call(t, h, "GET", "/devices/bad", "user", "", 100001)
}

func TestDeviceDetailAndRename(t *testing.T) {
	h := routes(t, &auth{}, &manager{})
	path := "/devices/" + id
	device := call(t, h, "GET", path, "user", "", 0).(map[string]any)
	if device["device_id"] != id || device["device_name"] != "电脑" || device["service_paired"] != true || device["user_last_login_at"] != "2026-12-15T08:00:00Z" {
		t.Fatalf("设备详情不符：%v", device)
	}
	call(t, h, "GET", "/devices/550e8400-e29b-41d4-a716-446655440001", "user", "", 300001)
	call(t, h, "PUT", path, "user", `{"device_name":"新名称"}`, 0)
	call(t, h, "PUT", path, "user", `{"device_name":"  "}`, 100002)
	call(t, h, "PUT", path, "", `{"device_name":"新名称"}`, 100006)
	call(t, h, "DELETE", path+"/pair", "", "", 100006)
}

func TestDevicePair(t *testing.T) {
	h := routes(t, &auth{}, &manager{})
	req := httptest.NewRequest("POST", "/device/pair", strings.NewReader(`{"pair_code":"012345","device_name":"电脑"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	var res struct {
		Data map[string]string `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || len(res.Data) != 1 || res.Data["device_id"] != id {
		t.Fatalf("配对只返回 ID：%s", w.Body.String())
	}
	call(t, h, "DELETE", "/devices/"+id+"/pair", "user", "", 0)
}

func (m *manager) IssuePairCode(context.Context, *dm.Empty, ...grpc.CallOption) (*dm.PairCode, error) {
	if m.issueErr != nil {
		return nil, m.issueErr
	}
	return &dm.PairCode{PairCode: "012345", ExpiresIn: 300}, nil
}

func TestIssuePairCode(t *testing.T) {
	m := &manager{}
	h := routes(t, &auth{}, m)
	data := call(t, h, "POST", "/device/pair-code", "user", "", 0).(map[string]any)
	if data["pair_code"] != "012345" || data["expires_in"] != float64(300) {
		t.Fatalf("配对码或有效期不符：%v", data)
	}
	m.issueErr = status.Error(codes.Internal, "存储错误")
	call(t, h, "POST", "/device/pair-code", "user", "", 900004)
}

func TestInvalidPairCodeMessage(t *testing.T) {
	h := routes(t, &auth{}, &manager{})
	req := httptest.NewRequest("POST", "/device/pair", strings.NewReader(`{"pair_code":"987654"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	var res struct {
		Code    int
		Message string
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.Code != 100006 || res.Message != "配对码无效或已过期" {
		t.Fatalf("配对码失效提示不符：%s", w.Body.String())
	}
}
