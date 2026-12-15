package logic

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/accesspb"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanage"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestLoginInvalidRequest(t *testing.T) {
	l := NewLoginLogic(t.Context(), &svc.ServiceContext{})
	for _, tc := range []struct {
		username, password, deviceID, name string
		code                               int32
	}{
		{"alice", "test", "not-uuid", "", 100001},
		{"alice", "test", "550e8400-e29b-11d4-a716-446655440000", "", 100001},
		{"alice", "", "", "", 100002},
		{"   ", "test", "", "", 100002},
		{strings.Repeat("名", 65), "test", "", "", 100001},
		{"alice", "test", "", strings.Repeat("名", 129), 100001},
		{"alice", "test", "", "   ", 100002},
	} {
		resp, err := l.Login(&accesspb.LoginRequest{Username: tc.username, Password: tc.password, DeviceId: tc.deviceID, DeviceName: tc.name})
		if err != nil || resp.GetCode() != tc.code || resp.GetData() != nil {
			t.Fatalf("参数校验失败: %v %v", resp, err)
		}
	}
}

type registrar struct {
	devicemanage.DeviceManage
	calls     int
	deleted   []string
	deleteErr error
	request   *devicemanage.RegisterDeviceRequest
	id        string
	err       error
}

func (r *registrar) RegisterDevice(ctx context.Context, in *devicemanage.RegisterDeviceRequest, _ ...grpc.CallOption) (*devicemanage.RegisterDeviceResponse, error) {
	r.calls++
	r.request = in
	md, _ := metadata.FromOutgoingContext(ctx)
	if keys := md.Get("x-service-key"); len(keys) != 1 || keys[0] != "access" {
		return nil, status.Error(codes.PermissionDenied, "服务认证失败")
	}
	return &devicemanage.RegisterDeviceResponse{DeviceId: r.id}, r.err
}

func (r *registrar) DeleteDevice(ctx context.Context, in *devicemanage.DeviceRequest, _ ...grpc.CallOption) (*devicemanage.Empty, error) {
	md, _ := metadata.FromOutgoingContext(ctx)
	if keys := md.Get("x-service-key"); len(keys) != 1 || keys[0] != "access" || ctx.Err() != nil {
		return nil, status.Error(codes.PermissionDenied, "无效的删除调用")
	}
	r.deleted = append(r.deleted, in.DeviceId)
	return &devicemanage.Empty{}, r.deleteErr
}

func TestLoginWithRegisteredDevice(t *testing.T) {
	t.Setenv("ICARUS_BACKEND_MANAGER_KEY", "")
	t.Setenv("ICARUS_BACKEND_ACCESS_RPC_KEY", "access")
	t.Setenv("ICARUS_BACKEND_USERNAME", "alice")
	t.Setenv("ICARUS_BACKEND_PASSWORD", " test ")
	r := miniredis.RunT(t)
	var c config.Config
	c.LoginRedis.Addr = r.Addr()
	c.DeviceManageRPC.Endpoints = []string{"127.0.0.1:18082"}
	c.DeviceManageRPC.NonBlock = true
	s, err := svc.NewServiceContext(c)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	manager := &registrar{id: uuid.NewString()}
	s.Manager = manager
	l := NewLoginLogic(t.Context(), s)
	login := func(user, password, id string, code int32) string {
		t.Helper()
		res, err := l.Login(&accesspb.LoginRequest{Username: user, Password: password, DeviceId: id, DeviceName: " 工作电脑 "})
		if err != nil || res == nil || res.Code != code {
			t.Fatalf("期望业务码 %d，实际 %d, err=%v", code, res.GetCode(), err)
		}
		if code != 0 && res.Data != nil {
			t.Fatal("失败时不应返回设备或密钥")
		}
		if code == 0 && (res.Data.GetDeviceId() != manager.id || res.Data.GetAccessKey() == "") {
			t.Fatal("未返回登记后的设备 ID 和登录凭据")
		}
		return res.Data.GetAccessKey()
	}
	key := "auth:login:" + manager.id
	first := login("alice", " test ", "", 0)
	if manager.request.DeviceId != "" || manager.request.DeviceName != "工作电脑" || r.TTL(key) != 30*24*time.Hour {
		t.Fatal("首次登录应向管理服务申请 ID 并建立 30 天登录态")
	}
	r.FastForward(time.Hour)
	login("alice", "test", manager.id, 100006)
	login("other", " test ", manager.id, 100006)
	if value, _ := r.Get(key); manager.calls != 1 || value != first || r.TTL(key) != 29*24*time.Hour+23*time.Hour {
		t.Fatal("账号校验失败不得登记设备或更改原登录态")
	}
	second := login("alice", " test ", strings.ToUpper(manager.id), 0)
	if value, _ := r.Get(key); manager.request.DeviceId != manager.id || value != second || first == second || len(r.Keys()) != 1 || r.TTL(key) != 30*24*time.Hour {
		t.Fatal("重复登录应复用设备、覆盖原密钥并续期")
	}
	r.SetError("ERR unavailable")
	login("alice", " test ", manager.id, 900004)
	if len(manager.deleted) != 0 {
		t.Fatal("不能清理已有设备或成功登记的设备")
	}
	manager.id = uuid.NewString()
	login("alice", " test ", "", 900004)
	if len(manager.deleted) != 1 || manager.deleted[0] != manager.id {
		t.Fatal("首次登录写 Redis 失败后未清理本次新设备")
	}
	manager.deleteErr = status.Error(codes.Unavailable, "设备服务不可用")
	login("alice", " test ", "", 900004)
	if len(manager.deleted) != 2 {
		t.Fatal("应尝试补偿且不能掩盖原存储错误")
	}
}

func TestLoginRegistrationFailure(t *testing.T) {
	user, err := model.NewUser("alice", "test")
	if err != nil {
		t.Fatal(err)
	}
	r := miniredis.RunT(t)
	cache := common.NewRedis(common.RedisConfig{Addr: r.Addr()})
	defer cache.Close()
	id := uuid.NewString()
	manager := &registrar{}
	logins := model.NewLoginModel(cache)
	if err := logins.SetLogin(t.Context(), id, "old"); err != nil {
		t.Fatal(err)
	}
	l := NewLoginLogic(t.Context(), &svc.ServiceContext{User: user, LoginModel: logins, Manager: manager, AccessRPCKey: "access"})
	for _, tc := range []struct {
		failure codes.Code
		want    int32
	}{
		{codes.NotFound, 300001}, {codes.InvalidArgument, 100001}, {codes.Unavailable, 900002},
		{codes.PermissionDenied, 900002}, {codes.DeadlineExceeded, 900003}, {codes.Internal, 900004},
		{codes.OK, 900001}, // 空登记结果不能作为 Redis 键。
	} {
		manager.err = status.Error(tc.failure, "内部错误")
		res, err := l.Login(&accesspb.LoginRequest{Username: "alice", Password: "test", DeviceId: id})
		if err != nil || res.GetCode() != tc.want || res.GetData() != nil {
			t.Fatalf("登记状态 %s 应返回 %d，实际 %v %v", tc.failure, tc.want, res, err)
		}
		if value, _ := r.Get("auth:login:" + id); value != "old" || len(r.Keys()) != 1 {
			t.Fatal("登记失败不能覆盖或新增登录态")
		}
	}
}

func TestAccessRequiresOwnServiceKey(t *testing.T) {
	t.Setenv("ICARUS_BACKEND_ACCESS_RPC_KEY", "  ")
	t.Setenv("ICARUS_BACKEND_USERNAME", "alice")
	t.Setenv("ICARUS_BACKEND_PASSWORD", "test")
	if _, err := svc.NewServiceContext(config.Config{}); err == nil || !strings.Contains(err.Error(), "ICARUS_BACKEND_ACCESS_RPC_KEY") {
		t.Fatalf("必须显式配置 Access 自身的服务密钥：%v", err)
	}
}
