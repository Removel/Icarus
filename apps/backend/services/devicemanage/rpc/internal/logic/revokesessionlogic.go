package logic

import (
	"context"

	pb "github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanagepb"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/svc"
)

type RevokeSessionLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewRevokeSessionLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RevokeSessionLogic {
	return &RevokeSessionLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *RevokeSessionLogic) RevokeSession(in *pb.DeviceRequest) (*pb.Empty, error) {
	id, err := deviceID(in.DeviceId)
	if err != nil {
		return nil, err
	}
	return changed(l.svcCtx.Devices.RevokeSession(l.ctx, id))
}
