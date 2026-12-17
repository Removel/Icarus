package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"github.com/zeromicro/go-zero/core/logx"
)

type DeleteServiceLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewDeleteServiceLogic(ctx context.Context, svcCtx *svc.ServiceContext) *DeleteServiceLogic {
	return &DeleteServiceLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

func (l *DeleteServiceLogic) DeleteService(in *servicemanagepb.ServiceRequest) (*servicemanagepb.Empty, error) {
	id, err := serviceID(in.GetServiceId())
	if err != nil {
		return nil, err
	}
	if err := l.svcCtx.Statuses.Offline(l.ctx, id); err != nil {
		return nil, serviceError(err)
	}
	if err := l.svcCtx.Services.Delete(l.ctx, id); err != nil {
		return nil, serviceError(err)
	}
	return &servicemanagepb.Empty{}, nil
}
