// Code scaffolded by goctl. Safe to edit.
// goctl 1.11.0

package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/devicemanage/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/api/internal/types"
	dm "github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanage"
)

type GetDeviceLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewGetDeviceLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetDeviceLogic {
	return &GetDeviceLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *GetDeviceLogic) GetDevice(req *types.DeviceRequest) (*types.DeviceResponse, error) {
	ctx, err := management(l.ctx, l.svcCtx)
	if err != nil {
		return nil, err
	}
	res, err := l.svcCtx.Manager.GetDevice(ctx, &dm.DeviceRequest{DeviceId: req.DeviceID})
	out := &types.DeviceResponse{Meta: meta(err)}
	if err == nil {
		a := view(res)
		out.Data = &a
	}
	return out, nil
}
