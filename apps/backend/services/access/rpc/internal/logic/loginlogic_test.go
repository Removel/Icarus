package logic

import (
	"context"
	"strings"
	"testing"

	"github.com/Removel/Icarus/apps/backend/services/access/rpc/accesspb"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanage"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func TestLoginInvalidRequest(t *testing.T) {
	l := NewLoginLogic(t.Context(), &svc.ServiceContext{})
	for _, tc := range []struct {
		name string
		req  *accesspb.LoginRequest
		code int32
	}{
		{"设备 ID", &accesspb.LoginRequest{Username: "alice", Password: "test", DeviceId: "not-uuid", LocalAgent: new(bool)}, 100001},
		{"UUID 版本", &accesspb.LoginRequest{Username: "alice", Password: "test", DeviceId: "550e8400-e29b-11d4-a716-446655440000", LocalAgent: new(bool)}, 100001},
		{"密码", &accesspb.LoginRequest{Username: "alice", LocalAgent: new(bool)}, 100002},
		{"用户名", &accesspb.LoginRequest{Username: "   ", Password: "test", LocalAgent: new(bool)}, 100002},
		{"用户名长度", &accesspb.LoginRequest{Username: strings.Repeat("名", 65), Password: "test", LocalAgent: new(bool)}, 100001},
		{"设备名称长度", &accesspb.LoginRequest{Username: "alice", Password: "test", DeviceName: strings.Repeat("名", 129), LocalAgent: new(bool)}, 100001},
		{"设备名称空白", &accesspb.LoginRequest{Username: "alice", Password: "test", DeviceName: "   ", LocalAgent: new(bool)}, 100002},
		{"缺少 local_agent", &accesspb.LoginRequest{Username: "alice", Password: "test"}, 100002},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := l.Login(tc.req)
			if err != nil || resp.GetCode() != tc.code || resp.GetData() != nil {
				t.Fatalf("参数校验失败: %v %v", resp, err)
			}
		})
	}
}

type sessionRegistrar struct {
	devicemanage.DeviceManage
	calls   int
	request *devicemanage.OpenSessionRequest
	id      string
	allow   bool
	err     error
}

func (r *sessionRegistrar) OpenSession(ctx context.Context, in *devicemanage.OpenSessionRequest, _ ...grpc.CallOption) (*devicemanage.Session, error) {
	r.calls++
	r.request = in
	md, _ := metadata.FromOutgoingContext(ctx)
	if keys := md.Get("x-service-key"); len(keys) != 1 || keys[0] != "access" {
		return nil, status.Error(codes.PermissionDenied, "服务认证失败")
	}
	if r.err != nil {
		return nil, r.err
	}
	return &devicemanage.Session{DeviceId: r.id, AllowControl: r.allow, LocalAgent: in.LocalAgent}, nil
}

func TestLoginSessions(t *testing.T) {
	user, err := model.NewUser("alice", " test ")
	if err != nil {
		t.Fatal(err)
	}
	manager := &sessionRegistrar{id: uuid.NewString(), allow: true}
	sessions := model.NewSessionModel(manager, "access")
	l := NewLoginLogic(t.Context(), &svc.ServiceContext{User: user, Sessions: sessions})
	login := func(password, id string, local bool, code int32) string {
		t.Helper()
		res, err := l.Login(&accesspb.LoginRequest{
			Username: "alice", Password: password, DeviceId: id, DeviceName: " 工作电脑 ", LocalAgent: proto.Bool(local),
		})
		if err != nil || res == nil || res.Code != code {
			t.Fatalf("期望业务码 %d，实际 %v, err=%v", code, res, err)
		}
		if code != 0 {
			return ""
		}
		if res.Data.DeviceId != manager.id || res.Data.AccessKey == "" || res.Data.LocalAgent != local || res.Data.AllowControl != manager.allow {
			t.Fatalf("登录结果错误：%v", res.Data)
		}
		if len(manager.request.AccessKeyHash) != 64 || manager.request.AccessKeyHash == res.Data.AccessKey || manager.request.LocalAgent != local {
			t.Fatalf("设备服务收到明文或错误权限：%v", manager.request)
		}
		return res.Data.AccessKey
	}
	first := login(" test ", "", true, 0)
	if manager.request.DeviceId != "" || manager.request.DeviceName != "工作电脑" {
		t.Fatalf("首次登录参数错误：%v", manager.request)
	}
	calls := manager.calls
	login("wrong", manager.id, true, 100006)
	if manager.calls != calls {
		t.Fatal("账号校验失败不能修改设备会话")
	}
	manager.allow = false
	second := login(" test ", strings.ToUpper(manager.id), false, 0)
	if first == second || manager.request.DeviceId != manager.id || manager.request.DeviceName != "工作电脑" {
		t.Fatalf("重新登录应轮换密钥并复用设备：%v", manager.request)
	}
}

func TestLoginRegistrationFailure(t *testing.T) {
	user, err := model.NewUser("alice", "test")
	if err != nil {
		t.Fatal(err)
	}
	manager := &sessionRegistrar{id: uuid.NewString(), allow: true}
	l := NewLoginLogic(t.Context(), &svc.ServiceContext{User: user, Sessions: model.NewSessionModel(manager, "access")})
	for _, tc := range []struct {
		failure codes.Code
		want    int32
	}{
		{codes.NotFound, 300001}, {codes.InvalidArgument, 100001}, {codes.Unavailable, 900002},
		{codes.PermissionDenied, 900002}, {codes.DeadlineExceeded, 900003}, {codes.Internal, 900004},
		{codes.OK, 900001},
	} {
		manager.err = status.Error(tc.failure, "内部错误")
		manager.id = uuid.NewString()
		if tc.failure == codes.OK {
			manager.id = ""
		}
		res, err := l.Login(&accesspb.LoginRequest{Username: "alice", Password: "test", LocalAgent: new(bool)})
		if err != nil || res.GetCode() != tc.want || res.GetData() != nil {
			t.Fatalf("登录状态 %s 应返回 %d，实际 %v %v", tc.failure, tc.want, res, err)
		}
	}
}

func TestAccessServiceContextWithoutRedis(t *testing.T) {
	t.Setenv("ICARUS_BACKEND_ACCESS_RPC_KEY", "access")
	t.Setenv("ICARUS_BACKEND_USERNAME", "alice")
	t.Setenv("ICARUS_BACKEND_PASSWORD", "test")
	var c config.Config
	c.DeviceManageRPC.Endpoints = []string{"127.0.0.1:18082"}
	c.DeviceManageRPC.NonBlock = true
	s, err := svc.NewServiceContext(c)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.Sessions == nil {
		t.Fatal("未初始化 SQL 会话客户端")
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
