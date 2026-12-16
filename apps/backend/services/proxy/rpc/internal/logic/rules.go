package logic

import (
	"context"
	"errors"

	"github.com/Removel/Icarus/apps/backend/services/access/rpc/access"
	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/internal/rule"
	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/proxypb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// 只转交用户登录凭据，不采信外部声明的身份。
func requireUser(ctx context.Context, client access.Access) error {
	md := metadata.MD{}
	for _, key := range []string{"authorization", "x-device-id"} {
		md.Set(key, metadata.ValueFromIncomingContext(ctx, key)...)
	}
	identity, err := client.CheckLogin(metadata.NewOutgoingContext(ctx, md), &access.CheckLoginRequest{})
	switch status.Code(err) {
	case codes.OK:
		if !identity.GetAllowControl() {
			return status.Error(codes.PermissionDenied, "设备未开放控制权限")
		}
		return nil
	case codes.Unauthenticated:
		return status.Error(codes.Unauthenticated, "身份认证失败")
	case codes.DeadlineExceeded:
		return status.Error(codes.DeadlineExceeded, "认证超时")
	default:
		return status.Error(codes.Unavailable, "认证服务不可用")
	}
}

func result(err error) (*proxypb.Empty, error) {
	switch {
	case err == nil:
		return &proxypb.Empty{}, nil
	case errors.Is(err, rule.ErrMissing):
		return nil, status.Error(codes.NotFound, err.Error())
	case errors.Is(err, rule.ErrInvalid):
		return nil, status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, rule.ErrExists):
		return nil, status.Error(codes.AlreadyExists, err.Error())
	default:
		return nil, status.Error(codes.Internal, "保存规则失败")
	}
}

func toMessage(r rule.Rule) *proxypb.Rule {
	return &proxypb.Rule{
		Action: r.Action, Target: r.Target, Path: r.Path, Method: r.Method, Protocol: r.Protocol,
		AllowUser: r.AllowUser, AllowAgent: r.AllowAgent, Enabled: r.Enabled, Description: r.Description,
	}
}

func fromMessage(r *proxypb.Rule) rule.Rule {
	return rule.Rule{
		Action: r.Action, Target: r.Target, Path: r.Path, Method: r.Method, Protocol: r.Protocol,
		AllowUser: r.AllowUser, AllowAgent: r.AllowAgent, Enabled: r.Enabled, Description: r.Description,
	}
}
