// Code scaffolded by goctl. Safe to edit.
// goctl 1.11.0

package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/devicemanage/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/api/internal/types"
	dm "github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanage"
)

type UnpairDeviceLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUnpairDeviceLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UnpairDeviceLogic {
	return &UnpairDeviceLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *UnpairDeviceLogic) UnpairDevice(req *types.DeviceRequest) (*types.EmptyResponse, error) {
	ctx, err := management(l.ctx, l.svcCtx)
	if err != nil {
		return nil, err
	}
	_, err = l.svcCtx.Manager.UnpairDevice(ctx, &dm.DeviceRequest{DeviceId: req.DeviceID})
	return &types.EmptyResponse{Meta: meta(err)}, nil
}
