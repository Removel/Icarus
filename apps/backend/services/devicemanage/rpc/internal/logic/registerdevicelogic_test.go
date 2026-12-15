package logic

import (
	"context"
	"errors"
	"strings"
	"testing"

	pb "github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanagepb"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/svc"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type registrationStore struct {
	svc.Devices
	createdID, name, loginID, deletedID string
	err                                 error
}

func (s *registrationStore) CreateDevice(_ context.Context, id, name string, paired bool) error {
	if paired {
		return errors.New("登录不应配对")
	}
	s.createdID, s.name = id, name
	return s.err
}

func (s *registrationStore) RecordLogin(_ context.Context, id string) error {
	s.loginID = id
	return s.err
}

func TestRegisterDevice(t *testing.T) {
	for _, tc := range []struct{ name, want string }{{"  工作电脑  ", "工作电脑"}, {"", "未命名设备"}} {
		store := new(registrationStore)
		l := NewRegisterDeviceLogic(t.Context(), &svc.ServiceContext{Devices: store})
		out, err := l.RegisterDevice(&pb.RegisterDeviceRequest{DeviceName: tc.name})
		id, parseErr := uuid.Parse(out.GetDeviceId())
		if err != nil || parseErr != nil || id.Version() != 4 || id.String() != store.createdID || store.name != tc.want || store.loginID != "" {
			t.Fatalf("首次登记未返回已保存的 UUID v4 和名称：%v %+v %v", out, store, err)
		}
	}
}

func TestRegisterDeviceReuse(t *testing.T) {
	store := new(registrationStore)
	l := NewRegisterDeviceLogic(t.Context(), &svc.ServiceContext{Devices: store})
	id := "550e8400-e29b-41d4-a716-446655440000"
	for _, name := range []string{"不改名", "  ", strings.Repeat("名", 129)} {
		store.loginID = ""
		out, err := l.RegisterDevice(&pb.RegisterDeviceRequest{DeviceId: strings.ToUpper(id), DeviceName: name})
		if err != nil || out.GetDeviceId() != id || store.loginID != id || store.createdID != "" {
			t.Fatalf("已有设备应忽略名称，只记录登录：%v %+v %v", out, store, err)
		}
	}
}

func TestRegisterDeviceInvalidInput(t *testing.T) {
	for _, req := range []*pb.RegisterDeviceRequest{
		{DeviceId: "bad"}, {DeviceId: "550e8400-e29b-11d4-a716-446655440000"},
		{DeviceName: "  "}, {DeviceName: "a\x00b"}, {DeviceName: strings.Repeat("名", 129)},
	} {
		l := NewRegisterDeviceLogic(t.Context(), &svc.ServiceContext{})
		if out, err := l.RegisterDevice(req); status.Code(err) != codes.InvalidArgument || out != nil {
			t.Fatalf("非法登记参数应在写库前拒绝：%v %v", out, err)
		}
	}
}

func TestRegisterDeviceFailure(t *testing.T) {
	for _, tc := range []struct {
		id      string
		failure error
		want    codes.Code
	}{
		{uuid.NewString(), model.ErrDeviceNotFound, codes.NotFound},
		{uuid.NewString(), context.DeadlineExceeded, codes.DeadlineExceeded},
		{"", errors.New("写入失败"), codes.Internal},
	} {
		store := &registrationStore{err: tc.failure}
		l := NewRegisterDeviceLogic(t.Context(), &svc.ServiceContext{Devices: store})
		out, err := l.RegisterDevice(&pb.RegisterDeviceRequest{DeviceId: tc.id})
		if out != nil || status.Code(err) != tc.want || (tc.id != "" && store.createdID != "") {
			t.Fatalf("登记失败不得返回或补建设备：%v %v", out, err)
		}
	}
}

func (s *registrationStore) DeleteDevice(_ context.Context, id string) error {
	s.deletedID = id
	return s.err
}

func TestDeleteDevice(t *testing.T) {
	store := new(registrationStore)
	l := NewDeleteDeviceLogic(t.Context(), &svc.ServiceContext{Devices: store})
	if _, err := l.DeleteDevice(&pb.DeviceRequest{DeviceId: "bad"}); status.Code(err) != codes.InvalidArgument || store.deletedID != "" {
		t.Fatalf("不应删除无效设备：%v", err)
	}
	id := uuid.NewString()
	if _, err := l.DeleteDevice(&pb.DeviceRequest{DeviceId: strings.ToUpper(id)}); err != nil || store.deletedID != id {
		t.Fatalf("删除目标错误：%v", err)
	}
	store.err = errors.New("存储错误")
	if _, err := l.DeleteDevice(&pb.DeviceRequest{DeviceId: id}); status.Code(err) != codes.Internal {
		t.Fatalf("未上报存储失败：%v", err)
	}
}
