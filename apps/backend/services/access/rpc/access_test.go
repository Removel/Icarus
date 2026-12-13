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
	if err := logins.SetPairKey(ctx, "pair-key"); err != nil {
		t.Fatal(err)
	}
	if ok, err := logins.PairAgent(ctx, "pair-key", device, "agent-key"); err != nil || !ok {
		t.Fatal("创建 Agent 登录态失败")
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

func newRPCFixture(t *testing.T) *rpcFixture {
	t.Helper()
	r := miniredis.RunT(t)
	cache := common.NewRedis(common.RedisConfig{Addr: r.Addr()})
	t.Cleanup(func() { cache.Close() })
	logins := model.NewLoginModel(cache)
	listener := bufconn.Listen(1024 * 1024)
	s := grpc.NewServer(grpc.UnaryInterceptor(common.RequireLogin(logins.CheckLogin, publicMethods...)))
	accesspb.RegisterAccessServer(s, server.NewAccessServer(&svc.ServiceContext{LoginModel: logins}))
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

func (f *rpcFixture) issue(t *testing.T) string {
	t.Helper()
	res, err := f.client.IssuePairKey(f.user, &accesspb.IssuePairKeyRequest{})
	if err != nil || res.GetCode() != 0 || res.GetData().GetPairKey() == "" || res.GetData().GetExpiresIn() != 300 {
		t.Fatalf("未签发配对密钥：%v", err)
	}
	return res.Data.PairKey
}

func (f *rpcFixture) pair(t *testing.T, key, id string, want int32) string {
	t.Helper()
	res, err := f.client.Pair(f.ctx, &accesspb.PairRequest{PairKey: key, DeviceId: id})
	if err != nil || res.GetCode() != want || (want != 0 && res.GetData() != nil) {
		t.Fatalf("配对期望业务码 %d，实际 %d，错误 %v", want, res.GetCode(), err)
	}
	return res.GetData().GetAccessKey()
}

func TestGetIdentity(t *testing.T) {
	f := newRPCFixture(t)
	agentDevice := uuid.NewString()
	key := f.pair(t, f.issue(t), agentDevice, 0)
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
	if _, err := c.Pair(ctx, &accesspb.PairRequest{}); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{
		accesspb.Access_IssuePairKey_FullMethodName,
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
		if _, err := c.IssuePairKey(invalid, &accesspb.IssuePairKeyRequest{}); status.Code(err) != codes.Unauthenticated {
			t.Fatalf("错误凭据应被拒绝：%v", err)
		}
	}
}

func TestPairLifecycle(t *testing.T) {
	f := newRPCFixture(t)
	device := f.device
	key := f.issue(t)
	f.pair(t, key, "bad-device", 100001)
	agentKey := f.pair(t, key, device, 0)
	if agentKey == "" || agentKey == key {
		t.Fatal("配对应消费一次性密钥并签发独立登录凭据")
	}
	f.pair(t, key, device, 100006)
	agent := metadata.AppendToOutgoingContext(f.withAuth(device, "Bearer "+agentKey), "identity-type", "user")
	rejected, err := f.client.IssuePairKey(agent, &accesspb.IssuePairKeyRequest{})
	if err != nil || rejected.GetCode() != 100007 || rejected.GetData() != nil {
		t.Fatalf("Agent 不应签发配对密钥：code=%d err=%v", rejected.GetCode(), err)
	}
	expiring := f.issue(t)
	f.redis.FastForward(5 * time.Minute)
	f.pair(t, expiring, device, 100006)
	if kind, err := f.logins.CheckLogin(f.ctx, device, agentKey); err != nil || kind != "agent" {
		t.Fatal("配对失败不能覆盖原 Agent 登录态")
	}
	newAgentKey := f.pair(t, f.issue(t), device, 0)
	if newAgentKey == "" || newAgentKey == agentKey {
		t.Fatal("重新配对应更换 Agent 凭据")
	}
	if _, err := f.client.IssuePairKey(agent, &accesspb.IssuePairKeyRequest{}); status.Code(err) != codes.Unauthenticated {
		t.Fatal("旧 Agent 凭据未失效")
	}
	f.redis.FastForward(365 * 24 * time.Hour)
	if kind, err := f.logins.CheckLogin(f.ctx, device, newAgentKey); err != nil || kind != "agent" {
		t.Fatal("Agent 登录态不应随 User 登录态过期")
	}
	if err := f.logins.SetLogin(f.ctx, device, "replacement"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.client.IssuePairKey(f.user, &accesspb.IssuePairKeyRequest{}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("旧密钥未失效：%v", err)
	}
}

func TestListLoginsRPC(t *testing.T) {
	f := newRPCFixture(t)
	device := f.device
	agent := f.withAuth(device, "Bearer "+f.pair(t, f.issue(t), device, 0))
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
	agentKey := f.pair(t, f.issue(t), device, 0)
	agent := f.withAuth(device, "Bearer "+agentKey)
	target := uuid.NewString()
	if err := f.logins.SetLogin(f.ctx, target, "other-user"); err != nil {
		t.Fatal(err)
	}
	targetAgentKey := f.pair(t, f.issue(t), target, 0)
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
	f.pair(t, "unavailable", f.device, 900004)
	if _, err := f.client.IssuePairKey(f.user, &accesspb.IssuePairKeyRequest{}); status.Code(err) != codes.Unavailable {
		t.Fatalf("存储故障不应当作凭据失效：%v", err)
	}
}
