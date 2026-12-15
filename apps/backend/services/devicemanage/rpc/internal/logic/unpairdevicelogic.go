package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanagepb"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/svc"
)

type UnpairDeviceLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUnpairDeviceLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UnpairDeviceLogic {
	return &UnpairDeviceLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *UnpairDeviceLogic) UnpairDevice(in *devicemanagepb.DeviceRequest) (*devicemanagepb.Empty, error) {
	id, err := deviceID(in.DeviceId)
	if err != nil {
		return nil, err
	}
	return changed(l.svcCtx.Devices.Unpair(l.ctx, id))
}
