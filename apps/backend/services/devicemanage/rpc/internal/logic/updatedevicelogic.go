package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanagepb"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/svc"
)

type UpdateDeviceLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUpdateDeviceLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UpdateDeviceLogic {
	return &UpdateDeviceLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *UpdateDeviceLogic) UpdateDevice(in *devicemanagepb.UpdateRequest) (*devicemanagepb.Empty, error) {
	id, err := deviceID(in.DeviceId)
	if err != nil {
		return nil, err
	}
	name, err := deviceName(in.DeviceName)
	if err != nil {
		return nil, err
	}
	return changed(l.svcCtx.Devices.Rename(l.ctx, id, name))
}
