package logic

import (
	"context"
	"time"

	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"github.com/zeromicro/go-zero/core/logx"
)

type GetServiceLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewGetServiceLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetServiceLogic {
	return &GetServiceLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

func (l *GetServiceLogic) GetService(in *servicemanagepb.ServiceRequest) (*servicemanagepb.ServiceDetail, error) {
	id, err := serviceID(in.GetServiceId())
	if err != nil {
		return nil, err
	}
	row, err := l.svcCtx.Services.Get(l.ctx, id)
	if err != nil {
		return nil, serviceError(err)
	}
	detail := &servicemanagepb.ServiceDetail{Service: serviceView(row, false)}
	if !row.Enabled {
		return detail, nil
	}
	state, err := l.svcCtx.Statuses.Get(l.ctx, id)
	if err != nil {
		return nil, serviceError(err)
	}
	if state != nil {
		detail.Service.Online = true
		detail.Capabilities = state.Capabilities
		detail.LastHeartbeatAt = state.LastHeartbeatAt.UTC().Format(time.RFC3339Nano)
	}
	return detail, nil
}
