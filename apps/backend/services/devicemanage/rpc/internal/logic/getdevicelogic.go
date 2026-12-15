package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanagepb"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/svc"
)

type GetDeviceLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewGetDeviceLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetDeviceLogic {
	return &GetDeviceLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *GetDeviceLogic) GetDevice(in *devicemanagepb.DeviceRequest) (*devicemanagepb.Device, error) {
	i, err := lookup(l.ctx, l.svcCtx, in.DeviceId)
	if err != nil {
		return nil, err
	}
	return summary(*i), nil
}
