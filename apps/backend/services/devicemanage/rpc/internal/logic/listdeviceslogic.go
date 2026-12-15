package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanagepb"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/svc"
)

type ListDevicesLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListDevicesLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListDevicesLogic {
	return &ListDevicesLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *ListDevicesLogic) ListDevices(in *devicemanagepb.Empty) (*devicemanagepb.DeviceList, error) {
	rows, err := l.svcCtx.Devices.List(l.ctx)
	if err != nil {
		return nil, storageError(err)
	}
	out := &devicemanagepb.DeviceList{}
	for _, i := range rows {
		out.Items = append(out.Items, summary(i))
	}
	return out, nil
}
