package main

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/accesspb"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/server"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/agentmanage"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/conf"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

func TestLoadLocalAccessConfig(t *testing.T) {
	t.Setenv("ICARUS_BACKEND_ETCD_ENDPOINT", "")
	var c config.Config
	if err := conf.Load("etc/access.yaml", &c, conf.UseEnv()); err != nil {
		t.Fatal(err)
	}
	if c.LoginRedis.Addr != "127.0.0.1:26379" {
		t.Fatalf("未加载本地登录态 Redis 地址：%q", c.LoginRedis.Addr)
	}
}

func TestLogoutCurrentLogin(t *testing.T) {
	r := miniredis.RunT(t)
	cache := common.NewRedis(common.RedisConfig{Addr: r.Addr()})
	defer cache.Close()
	logins := model.NewLoginModel(cache)
	accessServer := server.NewAccessServer(&svc.ServiceContext{LoginModel: logins})
	intercept := common.RequireLogin(logins.CheckLogin, publicMethods...)
	ctx := t.Context()
	device, other := uuid.NewString(), uuid.NewString()
	for id, key := range map[string]string{device: "user-key", other: "other-key"} {
		if err := logins.SetLogin(ctx, id, key); err != nil {
			t.Fatal(err)
		}
	}
	ticket, err := logins.BeginAgentLogin(ctx, device)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := logins.FinishAgentLogin(ctx, device, ticket, "agent-key"); err != nil || !ok {
		t.Fatal(err)
	}
	logout := func(key string, beforeDelete func()) (*accesspb.EmptyResponse, error) {
		t.Helper()
		incoming := metadata.NewIncomingContext(ctx, metadata.Pairs("x-device-id", device, "authorization", "Bearer "+key))
		info := &grpc.UnaryServerInfo{FullMethod: accesspb.Access_Logout_FullMethodName}
		res, err := intercept(incoming, &accesspb.LogoutRequest{}, info, func(ctx context.Context, req any) (any, error) {
			if beforeDelete != nil {
				beforeDelete()
			}
			return accessServer.Logout(ctx, req.(*accesspb.LogoutRequest))
		})
		if err != nil {
			return nil, err
		}
		return res.(*accesspb.EmptyResponse), nil
	}
	// 模拟拦截器放行后、删除前，同设备发生一次重新登录。
	res, err := logout("user-key", func() {
		if err := logins.SetLogin(ctx, device, "replacement"); err != nil {
			t.Fatal(err)
		}
	})
	if err != nil || res.GetCode() != 100006 {
		t.Fatalf("旧请求不应退出新登录态：%v %v", res, err)
	}
	for _, key := range []string{"agent-key", "replacement"} {
		res, err := logout(key, nil)
		if err != nil || res.GetCode() != 0 || res.GetMessage() != "success" {
			t.Fatalf("退出失败：%v %v", res, err)
		}
		if _, err := logout(key, nil); status.Code(err) != codes.Unauthenticated {
			t.Fatalf("退出后旧密钥仍然有效：%v", err)
		}
	}
	if kind, err := logins.CheckLogin(ctx, other, "other-key"); err != nil || kind != "user" {
		t.Fatal("退出影响了其他设备")
	}
	if err := logins.SetLogin(ctx, device, "current"); err != nil {
		t.Fatal(err)
	}
	res, err = logout("current", func() { r.SetError("ERR unavailable") })
	if err != nil || res.GetCode() != 900004 {
		t.Fatalf("删除失败时应返回存储错误：%v %v", res, err)
	}
}

type rpcFixture struct {
	ctx    context.Context
	user   context.Context
	device string
	redis  *miniredis.Miniredis
	logins *model.LoginModel
	conn   *grpc.ClientConn
	client accesspb.AccessClient
}

type verifier struct {
	agentmanage.AgentManage
	pause func()
}

func (v verifier) VerifyAgent(ctx context.Context, in *agentmanage.VerifyRequest, _ ...grpc.CallOption) (*agentmanage.Empty, error) {
	md, _ := metadata.FromOutgoingContext(ctx)
	if len(md.Get("x-service-key")) != 1 || md.Get("x-service-key")[0] != "verify" {
		return nil, status.Error(codes.PermissionDenied, "服务认证失败")
	}
	if in.AgentKey == "misconfigured" {
		return nil, (common.ServiceKeys{Access: "changed", Manager: "different"}).Check(metadata.NewIncomingContext(ctx, md), "changed")
	}
	if v.pause != nil {
		v.pause()
	}
	if in.AgentKey != "valid" {
		return nil, status.Error(codes.Unauthenticated, "凭据无效")
	}
	return &agentmanage.Empty{}, nil
}

func newRPCFixture(t *testing.T) *rpcFixture { return newFixture(t, verifier{}) }
func newFixture(t *testing.T, v verifier) *rpcFixture {
	t.Helper()
	r := miniredis.RunT(t)
	cache := common.NewRedis(common.RedisConfig{Addr: r.Addr()})
	t.Cleanup(func() { cache.Close() })
	logins := model.NewLoginModel(cache)
	listener := bufconn.Listen(1024 * 1024)
	s := grpc.NewServer(grpc.ChainUnaryInterceptor(internalAuth(common.ServiceKeys{Manager: "manager", Access: "verify"}), common.RequireLogin(logins.CheckLogin, publicMethods...)))
	accesspb.RegisterAccessServer(s, server.NewAccessServer(&svc.ServiceContext{LoginModel: logins, Manager: v, VerifyKey: "verify"}))
	go s.Serve(listener)
	t.Cleanup(s.Stop)
	conn, err := grpc.NewClient("passthrough:///access", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
		return listener.DialContext(ctx)
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	device := uuid.NewString()
	if err := logins.SetLogin(ctx, device, "secret"); err != nil {
		t.Fatal(err)
	}
	f := &rpcFixture{ctx: ctx, device: device, redis: r, logins: logins, conn: conn, client: accesspb.NewAccessClient(conn)}
	f.user = f.withAuth(device, "Bearer secret")
	return f
}

func (f *rpcFixture) withAuth(id, auth string) context.Context {
	return metadata.AppendToOutgoingContext(f.ctx, "x-device-id", id, "authorization", auth)
}

func (f *rpcFixture) loginAgent(t *testing.T, key, id string, want int32) string {
	t.Helper()
	res, err := f.client.AgentLogin(f.ctx, &accesspb.AgentLoginRequest{AgentKey: key, DeviceId: id})
	if err != nil || res.GetCode() != want || (want != 0 && res.GetData() != nil) {
		t.Fatalf("登录期望业务码 %d，实际 %d，错误 %v", want, res.GetCode(), err)
	}
	return res.GetData().GetAccessKey()
}

func TestGetIdentity(t *testing.T) {
	f := newRPCFixture(t)
	agentDevice := uuid.NewString()
	key := f.loginAgent(t, "valid", agentDevice, 0)
	agent := f.withAuth(agentDevice, "Bearer "+key)
	for _, tc := range []struct {
		ctx    context.Context
		kind   string
		device string
	}{
		{f.user, "user", f.device},
		{metadata.AppendToOutgoingContext(agent, "identity-type", "user"), "agent", agentDevice},
	} {
		got, err := f.client.GetIdentity(tc.ctx, &accesspb.GetIdentityRequest{})
		if err != nil || got.GetIdentityType() != tc.kind || got.GetDeviceId() != tc.device {
			t.Fatalf("应返回认证后的 %s 身份及设备，实际 %v，错误 %v", tc.kind, got, err)
		}
	}
	if _, err := f.client.Logout(agent, &accesspb.LogoutRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.client.GetIdentity(agent, &accesspb.GetIdentityRequest{}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("已退出的身份不应再被识别：%v", err)
	}
}

func TestAuthenticatedRPC(t *testing.T) {
	f := newRPCFixture(t)
	ctx, c, device := f.ctx, f.client, f.device
	if _, err := c.Login(ctx, &accesspb.LoginRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.AgentLogin(ctx, &accesspb.AgentLoginRequest{}); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{
		accesspb.Access_InvalidateAgentLogin_FullMethodName,
		accesspb.Access_Logout_FullMethodName,
		accesspb.Access_ListLogins_FullMethodName,
		accesspb.Access_RevokeLogin_FullMethodName,
		accesspb.Access_GetIdentity_FullMethodName,
	} {
		err := f.conn.Invoke(ctx, method, &accesspb.LogoutRequest{}, &accesspb.EmptyResponse{})
		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf("%s 未拒绝匿名调用：%v", method, err)
		}
	}
	for _, invalid := range []context.Context{
		f.withAuth(device, "secret"), f.withAuth(device, "Bearer wrong"), f.withAuth(uuid.NewString(), "Bearer secret"),
		metadata.AppendToOutgoingContext(f.withAuth(device, "Bearer secret"), "authorization", "Bearer other"),
	} {
		if _, err := c.GetIdentity(invalid, &accesspb.GetIdentityRequest{}); status.Code(err) != codes.Unauthenticated {
			t.Fatalf("错误凭据应被拒绝：%v", err)
		}
	}
}

func TestAgentLoginLifecycle(t *testing.T) {
	f := newRPCFixture(t)
	id := f.device
	f.loginAgent(t, "valid", "bad", 100001)
	key := f.loginAgent(t, "valid", id, 0)
	if key == "" || key == "valid" {
		t.Fatal("未签发临时凭据")
	}
	f.loginAgent(t, "wrong", id, 100006)
	f.loginAgent(t, "misconfigured", id, 900002)
	if kind, err := f.logins.CheckLogin(f.ctx, id, key); err != nil || kind != "agent" {
		t.Fatal("错误登录影响原凭据")
	}
	if next := f.loginAgent(t, "valid", id, 0); next == key {
		t.Fatal("重新登录应换发凭据")
	}
	if kind, _ := f.logins.CheckLogin(f.ctx, id, key); kind != "" {
		t.Fatal("旧凭据仍然有效")
	}
	f.redis.FlushAll()
	if f.loginAgent(t, "valid", id, 0) == "" {
		t.Fatal("无法重新登录")
	}
}

func TestInvalidateDuringLogin(t *testing.T) {
	reached, release := make(chan struct{}), make(chan struct{})
	f := newFixture(t, verifier{pause: func() { close(reached); <-release }})
	done := make(chan error, 1)
	go func() {
		out, err := f.client.AgentLogin(f.ctx, &accesspb.AgentLoginRequest{DeviceId: f.device, AgentKey: "valid"})
		if err == nil && (out.Code == 0 || out.Data != nil) {
			err = status.Error(codes.Internal, "撤销后仍发放凭据")
		}
		done <- err
	}()
	select {
	case <-reached:
	case err := <-done:
		t.Fatal("未验证", err)
	case <-f.ctx.Done():
		t.Fatal("未进入验证")
	}
	_, err := f.client.InvalidateAgentLogin(common.ServiceContext(f.ctx, "manager"), &accesspb.InvalidateAgentLoginRequest{DeviceId: f.device})
	close(release)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if f.redis.Exists("auth:agent:v2:" + f.device) {
		t.Fatal("旧请求写回了登录态")
	}
}

func TestListLoginsRPC(t *testing.T) {
	f := newRPCFixture(t)
	device := f.device
	agent := f.withAuth(device, "Bearer "+f.loginAgent(t, "valid", device, 0))
	denied, err := f.client.ListLogins(agent, &accesspb.ListLoginsRequest{})
	if err != nil || denied.GetCode() != 100007 || denied.GetData() != nil {
		t.Fatalf("Agent 不应查看登录列表：%v %v", denied, err)
	}
	other := uuid.NewString()
	if err := f.logins.SetLogin(f.ctx, other, "other-key"); err != nil {
		t.Fatal(err)
	}
	res, err := f.client.ListLogins(f.user, &accesspb.ListLoginsRequest{})
	if err != nil || res.GetCode() != 0 {
		t.Fatalf("查询登录列表失败：%v %v", res, err)
	}
	want := map[string]bool{"user:" + device: true, "agent:" + device: false, "user:" + other: false}
	for _, item := range res.GetData().GetItems() {
		key := item.IdentityType + ":" + item.DeviceId
		if current, ok := want[key]; !ok || item.IsCurrent != current {
			t.Fatalf("身份或当前设备标识错误：%v", item)
		}
		delete(want, key)
	}
	if len(want) != 0 {
		t.Fatalf("缺少登录态：%v", want)
	}
}

func TestRevokeLoginRPC(t *testing.T) {
	f := newRPCFixture(t)
	device := f.device
	agentKey := f.loginAgent(t, "valid", device, 0)
	agent := f.withAuth(device, "Bearer "+agentKey)
	target := uuid.NewString()
	if err := f.logins.SetLogin(f.ctx, target, "other-user"); err != nil {
		t.Fatal(err)
	}
	targetAgentKey := f.loginAgent(t, "valid", target, 0)
	revoke := func(caller context.Context, kind, deviceID string, want int32) {
		t.Helper()
		res, err := f.client.RevokeLogin(caller, &accesspb.RevokeLoginRequest{IdentityType: kind, DeviceId: deviceID})
		if err != nil || res.GetCode() != want || (want == 0 && res.GetMessage() != "success") {
			t.Fatalf("撤销目标 %s 的 %s 登录态：期望 %d，实际 %v，错误 %v", deviceID, kind, want, res, err)
		}
	}
	check := func(id, credential, want string) {
		t.Helper()
		kind, err := f.logins.CheckLogin(f.ctx, id, credential)
		if err != nil || kind != want {
			t.Fatalf("登录态不符合预期：%q %v", kind, err)
		}
	}
	revoke(agent, "user", target, 100007)
	revoke(f.user, "unknown", target, 100001)
	revoke(f.user, "user", "bad-device", 100001)
	revoke(f.user, "agent", "", 100002)
	check(target, "other-user", "user")
	check(target, targetAgentKey, "agent")
	revoke(f.user, "agent", target, 0)
	revoke(f.user, "agent", target, 0)
	check(target, targetAgentKey, "")
	check(target, "other-user", "user")
	revoke(f.user, "user", target, 0)
	check(target, "other-user", "")
	check(device, "secret", "user")
	check(device, agentKey, "agent")
}

func TestAuthStorageFailure(t *testing.T) {
	f := newRPCFixture(t)
	f.redis.SetError("ERR unavailable")
	f.loginAgent(t, "valid", f.device, 900004)
	if _, err := f.client.GetIdentity(f.user, &accesspb.GetIdentityRequest{}); status.Code(err) != codes.Unavailable {
		t.Fatalf("存储故障不应当作凭据失效：%v", err)
	}
}

func TestInternalCaller(t *testing.T) {
	keys := common.ServiceKeys{Manager: "manager", Access: "access"}
	check := internalAuth(keys)
	const method = accesspb.Access_InvalidateAgentLogin_FullMethodName
	for _, tc := range []struct {
		method, key string
		want        codes.Code
	}{
		{method, "", codes.Unauthenticated}, {method, "invalid", codes.Unauthenticated}, {method, "access", codes.PermissionDenied}, {method, "manager", codes.OK},
	} {
		ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("identity-type", "user", "x-service-key", tc.key))
		called := false
		_, err := check(ctx, nil, &grpc.UnaryServerInfo{FullMethod: tc.method}, func(context.Context, any) (any, error) { called = true; return nil, nil })
		if status.Code(err) != tc.want || called != (tc.want == codes.OK) {
			t.Fatalf("%s 期望 %v 实际 %v", tc.method, tc.want, err)
		}
	}
}
