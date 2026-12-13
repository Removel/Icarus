package logic

import (
	"context"
	"strings"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/access"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/api/internal/types"
	am "github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/agentmanage"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func management(ctx context.Context, s *svc.ServiceContext) (context.Context, error) {
	id, err := s.Access.GetIdentity(ctx, &access.GetIdentityRequest{})
	if err != nil {
		return nil, err
	}
	if id.GetIdentityType() != "user" {
		return nil, status.Error(codes.PermissionDenied, "仅 User 可管理实例")
	}
	return common.ServiceContext(ctx, s.ManagerKey), nil
}

func invalidate(ctx context.Context, s *svc.ServiceContext, id string) error {
	res, err := s.Access.InvalidateAgentLogin(ctx, &access.InvalidateAgentLoginRequest{DeviceId: strings.ToLower(id)})
	if err != nil {
		return err
	}
	if res == nil {
		return status.Error(codes.Internal, "未收到登录态清理结果")
	}
	switch res.Code {
	case 0:
		return nil
	case 900003:
		return status.Error(codes.DeadlineExceeded, "登录态清理超时")
	default:
		return status.Error(codes.Internal, "登录态清理失败")
	}
}

func meta(err error) types.Meta {
	if common.IsServiceAuthError(err) {
		return types.Meta{Code: 900002, Message: "服务暂不可用"}
	}
	switch status.Code(err) {
	case codes.OK:
		return types.Meta{Message: "success"}
	case codes.InvalidArgument:
		return types.Meta{Code: 100001, Message: "参数错误或地址未获准"}
	case codes.NotFound:
		return types.Meta{Code: 300001, Message: "实例不存在"}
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

func afterChange(ctx context.Context, s *svc.ServiceContext, id string) types.Meta {
	if invalidate(ctx, s, id) != nil {
		return types.Meta{Code: 300002, Message: "变更已保存，登录态撤销未确认"}
	}
	return meta(nil)
}

func view(a *am.Agent) types.Agent {
	return types.Agent{
		DeviceID:  a.DeviceId,
		Name:      a.Name,
		Endpoint:  a.Endpoint,
		Enabled:   a.Enabled,
		CreatedAt: a.CreatedAt,
		UpdatedAt: a.UpdatedAt,
	}
}
