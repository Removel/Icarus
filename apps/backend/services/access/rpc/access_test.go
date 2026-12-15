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
	{
		key := "replacement"
		res, err := logout(key, nil)
		if err != nil || res.GetCode() != 0 || res.GetMessage() != "success" {
			t.Fatalf("退出失败：%v %v", res, err)
		}
		if _, err := logout(key, nil); status.Code(err) != codes.Unauthenticated {
			t.Fatalf("退出后旧密钥仍然有效：%v", err)
		}
	}
	if valid, err := logins.CheckLogin(ctx, other, "other-key"); err != nil || !valid {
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
	s := grpc.NewServer(grpc.ChainUnaryInterceptor(common.RequireLogin(logins.CheckLogin, publicMethods...)))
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

func TestLogoutExpired(t *testing.T) {
	f := newRPCFixture(t)
	check := func(ctx context.Context, want string) {
		t.Helper()
		_, err := f.client.Logout(ctx, &accesspb.LogoutRequest{})
		if status.Code(err) != codes.Unauthenticated || status.Convert(err).Message() != want {
			t.Fatalf("退出期望 %q，实际 %v", want, err)
		}
	}
	check(f.withAuth(f.device, "Bearer wrong"), "未认证或凭据无效")
	if !f.redis.Exists("auth:login:" + f.device) {
		t.Fatal("错误密钥不能删除当前登录态")
	}
	f.redis.FastForward(30 * 24 * time.Hour)
	check(f.user, "登录态已过期")
	check(f.ctx, "未认证或凭据无效")
	f.redis.SetError("ERR unavailable")
	if _, err := f.client.Logout(f.user, &accesspb.LogoutRequest{}); status.Code(err) != codes.Unavailable {
		t.Fatalf("Redis 故障不能误报为过期：%v", err)
	}
}

func TestCheckLogin(t *testing.T) {
	f := newRPCFixture(t)
	f.redis.FastForward(23 * 24 * time.Hour)
	ctx := metadata.AppendToOutgoingContext(f.user, "identity-type", "agent")
	reply, err := f.client.CheckLogin(ctx, &accesspb.CheckLoginRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if reply.ProtoReflect().Descriptor().Fields().Len() != 0 || f.redis.TTL("auth:login:"+f.device) != 30*24*time.Hour {
		t.Fatal("登录校验应自动续期且不返回身份或设备信息")
	}
	if _, err := f.client.Logout(f.user, &accesspb.LogoutRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.client.CheckLogin(f.user, &accesspb.CheckLoginRequest{}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("退出后身份仍有效：%v", err)
	}
}

func TestAuthenticatedRPC(t *testing.T) {
	f := newRPCFixture(t)
	ctx, c, device := f.ctx, f.client, f.device
	if _, err := c.Login(ctx, &accesspb.LoginRequest{}); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{
		accesspb.Access_Logout_FullMethodName,
		accesspb.Access_ListLogins_FullMethodName,
		accesspb.Access_RevokeLogin_FullMethodName,
		accesspb.Access_CheckLogin_FullMethodName,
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
		if _, err := c.CheckLogin(invalid, &accesspb.CheckLoginRequest{}); status.Code(err) != codes.Unauthenticated {
			t.Fatalf("错误凭据应被拒绝：%v", err)
		}
	}
}

func TestListLoginsRPC(t *testing.T) {
	f := newRPCFixture(t)
	device := f.device
	other := uuid.NewString()
	if err := f.logins.SetLogin(f.ctx, other, "other-key"); err != nil {
		t.Fatal(err)
	}
	res, err := f.client.ListLogins(f.user, &accesspb.ListLoginsRequest{})
	if err != nil || res.GetCode() != 0 {
		t.Fatalf("查询登录列表失败：%v %v", res, err)
	}
	want := map[string]bool{device: true, other: false}
	for _, item := range res.GetData().GetItems() {
		if current, ok := want[item.DeviceId]; !ok || item.IsCurrent != current {
			t.Fatalf("设备 ID 或当前设备标识错误：%v", item)
		}
		delete(want, item.DeviceId)
	}
	if len(want) != 0 {
		t.Fatalf("缺少登录态：%v", want)
	}
}

func TestRevokeLoginRPC(t *testing.T) {
	f := newRPCFixture(t)
	device := f.device
	target := uuid.NewString()
	if err := f.logins.SetLogin(f.ctx, target, "other-user"); err != nil {
		t.Fatal(err)
	}
	revoke := func(deviceID string, want int32) {
		t.Helper()
		res, err := f.client.RevokeLogin(f.user, &accesspb.RevokeLoginRequest{DeviceId: deviceID})
		if err != nil || res.GetCode() != want || (want == 0 && res.GetMessage() != "success") {
			t.Fatalf("撤销设备 %s 的登录态：期望 %d，实际 %v，错误 %v", deviceID, want, res, err)
		}
	}
	check := func(id, credential string) {
		t.Helper()
		valid, err := f.logins.CheckLogin(f.ctx, id, credential)
		if err != nil || !valid {
			t.Fatalf("登录态不符合预期：%t %v", valid, err)
		}
	}
	revoke("bad-device", 100001)
	revoke("", 100002)
	check(target, "other-user")
	revoke(target, 0)
	if _, err := f.logins.CheckLogin(f.ctx, target, "other-user"); err != common.ErrLoginExpired {
		t.Fatalf("撤销后应无有效登录态：%v", err)
	}
	check(device, "secret")
	revoke(target, 0)
}

func TestAuthStorageFailure(t *testing.T) {
	f := newRPCFixture(t)
	f.redis.SetError("ERR unavailable")
	if _, err := f.client.CheckLogin(f.user, &accesspb.CheckLoginRequest{}); status.Code(err) != codes.Unavailable {
		t.Fatalf("存储故障不应当作凭据失效：%v", err)
	}
}
