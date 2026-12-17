package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"github.com/zeromicro/go-zero/core/logx"
)

type ListServicesLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewListServicesLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListServicesLogic {
	return &ListServicesLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

func (l *ListServicesLogic) ListServices(in *servicemanagepb.Empty) (*servicemanagepb.ServiceList, error) {
	rows, err := l.svcCtx.Services.List(l.ctx)
	if err != nil {
		return nil, serviceError(err)
	}
	ids := make([]string, 0, len(rows))
	for i := range rows {
		if rows[i].Enabled {
			ids = append(ids, rows[i].ServiceID)
		}
	}
	states, err := l.svcCtx.Statuses.List(l.ctx, ids)
	if err != nil {
		return nil, serviceError(err)
	}
	items := make([]*servicemanagepb.Service, len(rows))
	for i := range rows {
		items[i] = serviceView(&rows[i], states[rows[i].ServiceID] != nil)
	}
	return &servicemanagepb.ServiceList{Items: items}, nil
}
