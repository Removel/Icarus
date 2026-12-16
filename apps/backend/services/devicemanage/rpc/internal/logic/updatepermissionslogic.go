package logic

import (
	"context"

	pb "github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanagepb"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/svc"
)

type UpdatePermissionsLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUpdatePermissionsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UpdatePermissionsLogic {
	return &UpdatePermissionsLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *UpdatePermissionsLogic) UpdatePermissions(in *pb.UpdatePermissionsRequest) (*pb.Empty, error) {
	id, err := deviceID(in.DeviceId)
	if err != nil {
		return nil, err
	}
	return changed(l.svcCtx.Devices.UpdatePermissions(l.ctx, id, in.AllowControl, in.LocalAgent))
}
