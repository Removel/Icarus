package main

import (
	"context"
	"net"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/accesspb"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/server"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanage"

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
	if len(c.DeviceManageRPC.Endpoints) != 1 || c.DeviceManageRPC.Endpoints[0] != "127.0.0.1:18082" {
		t.Fatalf("未加载 Device Manage RPC 地址：%v", c.DeviceManageRPC.Endpoints)
	}
}

type memorySession struct {
	hash       string
	expires    time.Time
	allow      bool
	localAgent bool
}

type memoryDevices struct {
	devicemanage.DeviceManage
	mu       sync.Mutex
	sessions map[string]*memorySession
	checkErr error
	writeErr error
}

func newMemoryDevices() *memoryDevices {
	return &memoryDevices{sessions: make(map[string]*memorySession)}
}

func (m *memoryDevices) set(id, key string, allow, local bool, ttl time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions[id] = &memorySession{hash: model.AccessKeyHash(key), expires: time.Now().Add(ttl), allow: allow, localAgent: local}
}

func (m *memoryDevices) OpenSession(_ context.Context, in *devicemanage.OpenSessionRequest, _ ...grpc.CallOption) (*devicemanage.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.writeErr != nil {
		return nil, m.writeErr
	}
	id := in.DeviceId
	if id == "" {
		id = uuid.NewString()
	}
	allow := true
	if current, ok := m.sessions[id]; ok {
		allow = current.allow
	}
	m.sessions[id] = &memorySession{hash: in.AccessKeyHash, expires: time.Now().Add(30 * 24 * time.Hour), allow: allow, localAgent: in.LocalAgent}
	return &devicemanage.Session{DeviceId: id, AllowControl: allow, LocalAgent: in.LocalAgent, LoginExpiresAt: m.sessions[id].expires.Format(time.RFC3339)}, nil
}

func (m *memoryDevices) CheckSession(_ context.Context, in *devicemanage.CheckSessionRequest, _ ...grpc.CallOption) (*devicemanage.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.checkErr != nil {
		return nil, m.checkErr
	}
	session, ok := m.sessions[in.DeviceId]
	if !ok || session.hash == "" || !session.expires.After(time.Now()) {
		return nil, status.Error(codes.Unauthenticated, common.ErrLoginExpired.Error())
	}
	if session.hash != in.AccessKeyHash {
		return nil, status.Error(codes.Unauthenticated, common.ErrInvalidCredentials.Error())
	}
	if time.Until(session.expires) <= 7*24*time.Hour {
		session.expires = time.Now().Add(30 * 24 * time.Hour)
	}
	return &devicemanage.Session{DeviceId: in.DeviceId, AllowControl: session.allow, LocalAgent: session.localAgent, LoginExpiresAt: session.expires.Format(time.RFC3339)}, nil
}

func (m *memoryDevices) CloseSession(_ context.Context, in *devicemanage.CloseSessionRequest, _ ...grpc.CallOption) (*devicemanage.CloseSessionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.writeErr != nil {
		return nil, m.writeErr
	}
	session := m.sessions[in.DeviceId]
	if session == nil || session.hash == "" || session.hash != in.AccessKeyHash {
		return &devicemanage.CloseSessionResponse{Closed: false}, nil
	}
	session.hash, session.expires = "", time.Time{}
	return &devicemanage.CloseSessionResponse{Closed: true}, nil
}

func (m *memoryDevices) RevokeSession(_ context.Context, in *devicemanage.DeviceRequest, _ ...grpc.CallOption) (*devicemanage.Empty, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.writeErr != nil {
		return nil, m.writeErr
	}
	if session := m.sessions[in.DeviceId]; session != nil {
		session.hash, session.expires = "", time.Time{}
	}
	return &devicemanage.Empty{}, nil
}

func (m *memoryDevices) ListSessions(_ context.Context, _ *devicemanage.Empty, _ ...grpc.CallOption) (*devicemanage.SessionList, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.writeErr != nil {
		return nil, m.writeErr
	}
	ids := make([]string, 0, len(m.sessions))
	for id, session := range m.sessions {
		if session.hash != "" && session.expires.After(time.Now()) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	res := &devicemanage.SessionList{Items: make([]*devicemanage.Session, 0, len(ids))}
	for _, id := range ids {
		session := m.sessions[id]
		res.Items = append(res.Items, &devicemanage.Session{DeviceId: id, AllowControl: session.allow, LocalAgent: session.localAgent, LoginExpiresAt: session.expires.Format(time.RFC3339)})
	}
	return res, nil
}

type rpcFixture struct {
	ctx     context.Context
	user    context.Context
	device  string
	manager *memoryDevices
	logins  *model.SessionModel
	conn    *grpc.ClientConn
	client  accesspb.AccessClient
}

func newRPCFixture(t *testing.T) *rpcFixture {
	t.Helper()
	manager := newMemoryDevices()
	logins := model.NewSessionModel(manager, "access")
	listener := bufconn.Listen(1024 * 1024)
	s := grpc.NewServer(grpc.ChainUnaryInterceptor(common.RequireLogin(logins.CheckLogin, publicMethods...)))
	accesspb.RegisterAccessServer(s, server.NewAccessServer(&svc.ServiceContext{Sessions: logins}))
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
	manager.set(device, "secret", true, true, 30*24*time.Hour)
	f := &rpcFixture{ctx: ctx, device: device, manager: manager, logins: logins, conn: conn, client: accesspb.NewAccessClient(conn)}
	f.user = f.withAuth(device, "Bearer secret")
	return f
}

func (f *rpcFixture) withAuth(id, auth string) context.Context {
	return metadata.AppendToOutgoingContext(f.ctx, "x-device-id", id, "authorization", auth)
}

func TestLogoutCurrentLogin(t *testing.T) {
	f := newRPCFixture(t)
	other := uuid.NewString()
	f.manager.set(other, "other-key", true, false, 30*24*time.Hour)
	logout := func(key string, beforeDelete func()) (*accesspb.EmptyResponse, error) {
		t.Helper()
		incoming := metadata.NewIncomingContext(f.ctx, metadata.Pairs("x-device-id", f.device, "authorization", "Bearer "+key))
		info := &grpc.UnaryServerInfo{FullMethod: accesspb.Access_Logout_FullMethodName}
		accessServer := server.NewAccessServer(&svc.ServiceContext{Sessions: f.logins})
		res, err := common.RequireLogin(f.logins.CheckLogin, publicMethods...)(incoming, &accesspb.LogoutRequest{}, info, func(ctx context.Context, req any) (any, error) {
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
	res, err := logout("secret", func() {
		_, _ = f.manager.OpenSession(f.ctx, &devicemanage.OpenSessionRequest{DeviceId: f.device, AccessKeyHash: model.AccessKeyHash("replacement")})
	})
	if err != nil || res.GetCode() != 100006 {
		t.Fatalf("旧请求不应退出新登录态：%v %v", res, err)
	}
	res, err = logout("replacement", nil)
	if err != nil || res.GetCode() != 0 {
		t.Fatalf("退出失败：%v %v", res, err)
	}
	if _, err := logout("replacement", nil); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("退出后旧密钥仍然有效：%v", err)
	}
	if _, err := f.logins.CheckLogin(f.ctx, other, "other-key"); err != nil {
		t.Fatal("退出影响了其他设备")
	}
	f.manager.set(f.device, "current", true, true, 30*24*time.Hour)
	f.manager.writeErr = status.Error(codes.Internal, "存储失败")
	if res, err := logout("current", nil); err != nil || res.GetCode() != 900004 {
		t.Fatalf("删除失败时应返回存储错误：%v %v", res, err)
	}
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
	f.manager.set(f.device, "secret", true, true, -time.Hour)
	check(f.user, "登录态已过期")
	check(f.ctx, "未认证或凭据无效")
	f.manager.checkErr = status.Error(codes.Unavailable, "存储不可用")
	if _, err := f.client.Logout(f.user, &accesspb.LogoutRequest{}); status.Code(err) != codes.Unavailable {
		t.Fatalf("存储故障不能误报为过期：%v", err)
	}
}

func TestCheckLogin(t *testing.T) {
	f := newRPCFixture(t)
	f.manager.set(f.device, "secret", true, true, 6*24*time.Hour)
	reply, err := f.client.CheckLogin(f.user, &accesspb.CheckLoginRequest{})
	if err != nil || !reply.AllowControl || !reply.LocalAgent {
		t.Fatalf("登录校验未返回设备权限：%v %v", reply, err)
	}
	f.manager.mu.Lock()
	remaining := time.Until(f.manager.sessions[f.device].expires)
	f.manager.mu.Unlock()
	if remaining < 29*24*time.Hour {
		t.Fatalf("登录校验未自动续期：%v", remaining)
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
	for _, method := range []string{
		accesspb.Access_Logout_FullMethodName, accesspb.Access_ListLogins_FullMethodName,
		accesspb.Access_RevokeLogin_FullMethodName, accesspb.Access_CheckLogin_FullMethodName,
	} {
		err := f.conn.Invoke(f.ctx, method, &accesspb.LogoutRequest{}, &accesspb.EmptyResponse{})
		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf("%s 未拒绝匿名调用：%v", method, err)
		}
	}
	for _, invalid := range []context.Context{
		f.withAuth(f.device, "secret"), f.withAuth(f.device, "Bearer wrong"), f.withAuth(uuid.NewString(), "Bearer secret"),
		metadata.AppendToOutgoingContext(f.withAuth(f.device, "Bearer secret"), "authorization", "Bearer other"),
	} {
		if _, err := f.client.CheckLogin(invalid, &accesspb.CheckLoginRequest{}); status.Code(err) != codes.Unauthenticated {
			t.Fatalf("错误凭据应被拒绝：%v", err)
		}
	}
}

func TestListLoginsRPC(t *testing.T) {
	f := newRPCFixture(t)
	other := uuid.NewString()
	f.manager.set(other, "other-key", false, false, 30*24*time.Hour)
	res, err := f.client.ListLogins(f.user, &accesspb.ListLoginsRequest{})
	if err != nil || res.GetCode() != 0 || len(res.GetData().GetItems()) != 2 {
		t.Fatalf("查询登录列表失败：%v %v", res, err)
	}
	for _, item := range res.Data.Items {
		if item.DeviceId == f.device && (!item.IsCurrent || !item.AllowControl || !item.LocalAgent) {
			t.Fatalf("当前设备字段错误：%v", item)
		}
		if item.DeviceId == other && (item.IsCurrent || item.AllowControl || item.LocalAgent) {
			t.Fatalf("其他设备字段错误：%v", item)
		}
	}
	f.manager.set(f.device, "secret", false, true, 30*24*time.Hour)
	if res, err := f.client.ListLogins(f.user, &accesspb.ListLoginsRequest{}); err != nil || res.Code != 100007 {
		t.Fatalf("禁止控制的设备不能管理登录列表：%v %v", res, err)
	}
}

func TestRevokeLoginRPC(t *testing.T) {
	f := newRPCFixture(t)
	target := uuid.NewString()
	f.manager.set(target, "other-user", true, true, 30*24*time.Hour)
	revoke := func(deviceID string, want int32) {
		t.Helper()
		res, err := f.client.RevokeLogin(f.user, &accesspb.RevokeLoginRequest{DeviceId: deviceID})
		if err != nil || res.GetCode() != want {
			t.Fatalf("撤销设备 %s：期望 %d，实际 %v，错误 %v", deviceID, want, res, err)
		}
	}
	revoke("bad-device", 100001)
	revoke("", 100002)
	revoke(target, 0)
	if _, err := f.logins.CheckLogin(f.ctx, target, "other-user"); err != common.ErrLoginExpired {
		t.Fatalf("撤销后应无有效登录态：%v", err)
	}
	revoke(target, 0)
	revoke(uuid.NewString(), 0)
}

func TestAuthStorageFailure(t *testing.T) {
	f := newRPCFixture(t)
	f.manager.checkErr = status.Error(codes.Unavailable, "存储不可用")
	if _, err := f.client.CheckLogin(f.user, &accesspb.CheckLoginRequest{}); status.Code(err) != codes.Unavailable {
		t.Fatalf("存储故障不应当作凭据失效：%v", err)
	}
}
