package logic

import (
	"context"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/proxypb"

	"github.com/zeromicro/go-zero/core/logx"
)

type ResolveLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewResolveLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ResolveLogic {
	return &ResolveLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

// 只传路由信息，实际请求体和双向流留在 HTTP 入口。
func (l *ResolveLogic) Resolve(in *proxypb.ResolveRequest) (*proxypb.ResolveResponse, error) {
	upstream, ok := l.svcCtx.Config.Targets[in.Target]
	if !ok {
		return &proxypb.ResolveResponse{Code: 200001}, nil
	}
	r, ok := l.svcCtx.Rules.Match(in.Target, in.Method, in.Path)
	if !ok {
		return &proxypb.ResolveResponse{Code: 200002}, nil
	}
	if !r.Enabled {
		return &proxypb.ResolveResponse{Code: 200003}, nil
	}
	if (r.Protocol == "websocket") != in.Websocket {
		return &proxypb.ResolveResponse{Code: 200006}, nil
	}
	if err := requireUser(l.ctx, l.svcCtx.Access); err != nil {
		return nil, err
	}
	if !r.Allows("user") {
		return nil, status.Error(codes.PermissionDenied, "权限不足")
	}
	return &proxypb.ResolveResponse{Upstream: upstream, Protocol: r.Protocol, IdentityType: "user"}, nil
}
