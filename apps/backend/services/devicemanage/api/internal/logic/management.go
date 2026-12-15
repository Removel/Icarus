package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/access"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/api/internal/types"
	dm "github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanage"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func management(ctx context.Context, s *svc.ServiceContext) (context.Context, error) {
	identity, err := s.Access.CheckLogin(ctx, &access.CheckLoginRequest{})
	if err != nil {
		return nil, err
	}
	if !identity.GetAllowControl() {
		return nil, status.Error(codes.PermissionDenied, "无权执行此操作")
	}
	return common.ServiceContext(ctx, s.ManagerKey), nil
}

func meta(err error) types.Meta {
	if common.IsServiceAuthError(err) {
		return types.Meta{Code: 900002, Message: "服务暂不可用"}
	}
	switch status.Code(err) {
	case codes.OK:
		return types.Meta{Message: "success"}
	case codes.InvalidArgument:
		return types.Meta{Code: 100001, Message: "参数错误"}
	case codes.NotFound:
		return types.Meta{Code: 300001, Message: "设备不存在"}
	case codes.AlreadyExists:
		return types.Meta{Code: 300002, Message: "设备已配对"}
	case codes.Unauthenticated:
		return types.Meta{Code: 100006, Message: "未认证或凭据无效"}
	case codes.PermissionDenied:
		return types.Meta{Code: 100007, Message: "无权执行此操作"}
	case codes.DeadlineExceeded:
		return types.Meta{Code: 900003, Message: "操作超时"}
	case codes.Internal:
		return types.Meta{Code: 900004, Message: "存储服务异常"}
	default:
		return types.Meta{Code: 900002, Message: "服务暂不可用"}
	}
}

func view(a *dm.Device) types.Device {
	return types.Device{
		DeviceID:        a.DeviceId,
		DeviceName:      a.DeviceName,
		AllowControl:    a.AllowControl,
		LocalAgent:      a.LocalAgent,
		UserLastLoginAt: a.UserLastLoginAt,
		CreatedAt:       a.CreatedAt,
		UpdatedAt:       a.UpdatedAt,
	}
}
