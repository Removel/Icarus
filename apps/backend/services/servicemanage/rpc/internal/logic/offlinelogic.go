package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/common/serviceauth"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/svc"
	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type OfflineLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewOfflineLogic(ctx context.Context, svcCtx *svc.ServiceContext) *OfflineLogic {
	return &OfflineLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *OfflineLogic) Offline(_ *pb.Empty) (*pb.Empty, error) {
	id := serviceauth.FromContext(l.ctx).GetServiceId()
	if id == "" {
		return nil, status.Error(codes.Unauthenticated, "缺少服务身份")
	}
	if err := l.svcCtx.Statuses.Offline(l.ctx, id); err != nil {
		return nil, serviceError(err)
	}
	return &pb.Empty{}, nil
}
