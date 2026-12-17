package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/credential"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/svc"
	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type ResolveProxyLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewResolveProxyLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ResolveProxyLogic {
	return &ResolveProxyLogic{ctx: ctx, svcCtx: svcCtx}
}

// ResolveProxy 仅供后端 API 调用，来源用户凭据由拦截器校验。
func (l *ResolveProxyLogic) ResolveProxy(in *pb.ResolveProxyRequest) (*pb.ResolveProxyResponse, error) {
	name := in.GetServiceName()
	if !validServiceName(name) {
		return nil, status.Error(codes.InvalidArgument, "服务名称无效")
	}
	target, err := l.svcCtx.Services.ByName(l.ctx, name)
	if err != nil {
		return nil, serviceError(err)
	}
	if !target.Enabled || !target.AllowUserControl {
		return nil, status.Error(codes.PermissionDenied, "目标服务已禁用或不允许用户操作")
	}
	if err := checkTarget(l.ctx, l.svcCtx.Statuses, target); err != nil {
		return nil, err
	}
	if l.svcCtx.KeyCipher == nil || target.UserKeyHash == nil {
		return nil, status.Error(codes.FailedPrecondition, "缺少用户凭据配置")
	}
	key, err := l.svcCtx.KeyCipher.Open(nil, nil, target.UserKeyEncrypted, []byte("user:"+target.ServiceID))
	if err != nil || credential.Hash(string(key)) != *target.UserKeyHash {
		return nil, status.Error(codes.FailedPrecondition, "目标服务用户凭据无效")
	}
	return &pb.ResolveProxyResponse{Url: *target.URL, UserKey: string(key)}, nil
}
