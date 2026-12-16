package logic

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	pb "github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanagepb"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/svc"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type sessionStore struct {
	svc.Devices
	createdID, reopenedID, name, hash string
	localAgent                        bool
	err                               error
}

func (s *sessionStore) CreateSession(_ context.Context, id, name, hash string, localAgent bool) (*model.Session, error) {
	s.createdID, s.name, s.hash, s.localAgent = id, name, hash, localAgent
	return &model.Session{DeviceID: id, AllowControl: true, LocalAgent: localAgent, LoginExpiresAt: time.Now().Add(30 * 24 * time.Hour)}, s.err
}

func (s *sessionStore) ReopenSession(_ context.Context, id, hash string, localAgent bool) (*model.Session, error) {
	s.reopenedID, s.hash, s.localAgent = id, hash, localAgent
	return &model.Session{DeviceID: id, LocalAgent: localAgent, LoginExpiresAt: time.Now().Add(30 * 24 * time.Hour)}, s.err
}

func TestOpenSession(t *testing.T) {
	hash := strings.Repeat("a", 64)
	store := new(sessionStore)
	l := NewOpenSessionLogic(t.Context(), &svc.ServiceContext{Devices: store})
	created, err := l.OpenSession(&pb.OpenSessionRequest{DeviceName: " 工作电脑 ", AccessKeyHash: hash, LocalAgent: true})
	if err != nil || created.DeviceId != store.createdID || uuid.Validate(store.createdID) != nil || store.name != "工作电脑" || !store.localAgent || !created.AllowControl {
		t.Fatalf("首次登录创建错误：%v %+v %+v", err, created, store)
	}
	id := uuid.NewString()
	reopened, err := l.OpenSession(&pb.OpenSessionRequest{DeviceId: strings.ToUpper(id), DeviceName: "不改名", AccessKeyHash: hash})
	if err != nil || reopened.DeviceId != id || store.reopenedID != id || store.localAgent {
		t.Fatalf("已有设备登录错误：%v %+v %+v", err, reopened, store)
	}
}

func TestSessionValidationAndErrors(t *testing.T) {
	store := new(sessionStore)
	l := NewOpenSessionLogic(t.Context(), &svc.ServiceContext{Devices: store})
	for _, req := range []*pb.OpenSessionRequest{
		{AccessKeyHash: "bad"}, {AccessKeyHash: strings.Repeat("a", 64), DeviceId: "bad"},
		{AccessKeyHash: strings.Repeat("a", 64), DeviceName: "  "},
	} {
		if out, err := l.OpenSession(req); status.Code(err) != codes.InvalidArgument || out != nil {
			t.Fatalf("非法会话参数应在写库前拒绝：%v %v", out, err)
		}
	}
	store.err = model.ErrDeviceNotFound
	if _, err := l.OpenSession(&pb.OpenSessionRequest{DeviceId: uuid.NewString(), AccessKeyHash: strings.Repeat("a", 64)}); status.Code(err) != codes.NotFound {
		t.Fatalf("未知设备应返回 NotFound：%v", err)
	}
	store.err = errors.New("写入失败")
	if _, err := l.OpenSession(&pb.OpenSessionRequest{AccessKeyHash: strings.Repeat("a", 64)}); status.Code(err) != codes.Internal {
		t.Fatalf("存储错误应返回 Internal：%v", err)
	}
}

func TestCheckSessionErrorMapping(t *testing.T) {
	store := new(checkSessionStore)
	check := NewCheckSessionLogic(t.Context(), &svc.ServiceContext{Devices: store})
	for _, tc := range []struct {
		err  error
		want codes.Code
	}{{model.ErrSessionExpired, codes.Unauthenticated}, {model.ErrSessionInvalid, codes.Unauthenticated}, {errors.New("db"), codes.Internal}} {
		store.err = tc.err
		if _, err := check.CheckSession(&pb.CheckSessionRequest{DeviceId: uuid.NewString(), AccessKeyHash: strings.Repeat("a", 64)}); status.Code(err) != tc.want {
			t.Fatalf("会话错误 %v 应映射为 %v，实际 %v", tc.err, tc.want, err)
		}
	}
}

// 本替身只用于错误映射，具体校验由 Store 的集成测试覆盖。
type checkSessionStore struct {
	svc.Devices
	err error
}

func (s *checkSessionStore) CheckSession(context.Context, string, string) (*model.Session, error) {
	return nil, s.err
}
