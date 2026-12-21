package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/svc"
	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type ResolveEventTargetLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewResolveEventTargetLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ResolveEventTargetLogic {
	return &ResolveEventTargetLogic{ctx: ctx, svcCtx: svcCtx}
}

// 内部事件投递不依赖用户控制权限、Agent 控制权限或工具声明。
func (l *ResolveEventTargetLogic) ResolveEventTarget(in *pb.ResolveEventTargetRequest) (*pb.ResolveEventTargetResponse, error) {
	name := in.GetServiceName()
	if !validServiceName(name) {
		return nil, status.Error(codes.InvalidArgument, "服务名称无效")
	}
	target, err := l.svcCtx.Services.ByName(l.ctx, name)
	if err != nil {
		return nil, serviceError(err)
	}
	if !target.Enabled {
		return nil, status.Error(codes.PermissionDenied, "目标服务已禁用")
	}
	if err := checkTarget(l.ctx, l.svcCtx.Statuses, target); err != nil {
		return nil, err
	}
	return &pb.ResolveEventTargetResponse{
		ServiceId: target.ServiceID, Url: *target.URL, AllowUserControl: target.AllowUserControl,
	}, nil
}
