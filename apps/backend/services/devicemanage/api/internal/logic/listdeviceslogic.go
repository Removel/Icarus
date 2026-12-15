// Code scaffolded by goctl. Safe to edit.
// goctl 1.11.0

package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/devicemanage/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/api/internal/types"
	dm "github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanage"
)

type ListDevicesLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListDevicesLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListDevicesLogic {
	return &ListDevicesLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *ListDevicesLogic) ListDevices() (*types.ListResponse, error) {
	ctx, err := management(l.ctx, l.svcCtx)
	if err != nil {
		return nil, err
	}
	res, err := l.svcCtx.Manager.ListDevices(ctx, &dm.Empty{})
	out := &types.ListResponse{Meta: meta(err)}
	if err == nil {
		out.Data = &types.DeviceList{Items: make([]types.Device, 0, len(res.Items))}
		for _, r := range res.Items {
			out.Data.Items = append(out.Data.Items, view(r))
		}
	}
	return out, nil
}
