package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/devicemanage/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/api/internal/types"
	dm "github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanage"
)

type UpdatePermissionsLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUpdatePermissionsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UpdatePermissionsLogic {
	return &UpdatePermissionsLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *UpdatePermissionsLogic) UpdatePermissions(req *types.PermissionsRequest) (*types.EmptyResponse, error) {
	ctx, err := management(l.ctx, l.svcCtx)
	if err != nil {
		return nil, err
	}
	_, err = l.svcCtx.Manager.UpdatePermissions(ctx, &dm.UpdatePermissionsRequest{
		DeviceId: req.DeviceID, AllowControl: *req.AllowControl, LocalAgent: *req.LocalAgent,
	})
	return &types.EmptyResponse{Meta: meta(err)}, nil
}
