package logic

import (
	"context"
	"errors"
	"time"

	pb "github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanagepb"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/svc"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func lookup(ctx context.Context, s *svc.ServiceContext, raw string) (*model.Device, error) {
	id, err := deviceID(raw)
	if err != nil {
		return nil, err
	}
	i, err := s.Devices.Get(ctx, id)
	if err != nil {
		return nil, storageError(err)
	}
	return i, nil
}

func summary(i model.Device) *pb.Device {
	out := &pb.Device{
		DeviceId: i.DeviceID, DeviceName: i.DeviceName,
		AllowControl: i.AllowControl, LocalAgent: i.LocalAgent,
		CreatedAt: i.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt: i.UpdatedAt.UTC().Format(time.RFC3339),
	}
	if i.UserLastLoginAt != nil {
		out.UserLastLoginAt = i.UserLastLoginAt.UTC().Format(time.RFC3339)
	}
	return out
}

func sessionView(i *model.Session) *pb.Session {
	if i == nil {
		return nil
	}
	return &pb.Session{
		DeviceId: i.DeviceID, AllowControl: i.AllowControl, LocalAgent: i.LocalAgent,
		LoginExpiresAt: i.LoginExpiresAt.UTC().Format(time.RFC3339),
	}
}

func changed(err error) (*pb.Empty, error) {
	if err != nil {
		return nil, storageError(err)
	}
	return &pb.Empty{}, nil
}

func storageError(err error) error {
	switch {
	case errors.Is(err, model.ErrSessionExpired):
		return status.Error(codes.Unauthenticated, "登录态已过期")
	case errors.Is(err, model.ErrSessionInvalid):
		return status.Error(codes.Unauthenticated, "未认证或凭据无效")
	case errors.Is(err, model.ErrDeviceNotFound):
		return status.Error(codes.NotFound, "设备不存在")
	case errors.Is(err, context.DeadlineExceeded):
		return status.Error(codes.DeadlineExceeded, "操作超时")
	default:
		return status.Error(codes.Internal, "存储服务异常")
	}
}
