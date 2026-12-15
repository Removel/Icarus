// Code scaffolded by goctl. Safe to edit.
// goctl 1.11.0

package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/devicemanage/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/api/internal/types"
	dm "github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanage"
)

type UpdateDeviceLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUpdateDeviceLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UpdateDeviceLogic {
	return &UpdateDeviceLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *UpdateDeviceLogic) UpdateDevice(req *types.UpdateRequest) (*types.EmptyResponse, error) {
	ctx, err := management(l.ctx, l.svcCtx)
	if err != nil {
		return nil, err
	}
	_, err = l.svcCtx.Manager.UpdateDevice(ctx, &dm.UpdateRequest{
		DeviceId:   req.DeviceID,
		DeviceName: req.DeviceName,
	})
	return &types.EmptyResponse{Meta: meta(err)}, nil
}
