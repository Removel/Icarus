package logic

import (
	"context"

	pb "github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanagepb"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/svc"
)

type DeleteDeviceLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewDeleteDeviceLogic(ctx context.Context, svcCtx *svc.ServiceContext) *DeleteDeviceLogic {
	return &DeleteDeviceLogic{ctx: ctx, svcCtx: svcCtx}
}

// DeleteDevice 仅供 Access 补偿首次登录失败。
func (l *DeleteDeviceLogic) DeleteDevice(in *pb.DeviceRequest) (*pb.Empty, error) {
	id, err := deviceID(in.DeviceId)
	if err != nil {
		return nil, err
	}
	return changed(l.svcCtx.Devices.DeleteDevice(l.ctx, id))
}
