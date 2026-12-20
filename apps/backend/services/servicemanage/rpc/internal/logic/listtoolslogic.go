package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/svc"
	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"
)

type ListToolsLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListToolsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListToolsLogic {
	return &ListToolsLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *ListToolsLogic) ListTools(_ *pb.Empty) (*pb.ToolList, error) {
	if err := requireAgent(l.ctx); err != nil {
		return nil, err
	}
	rows, err := l.svcCtx.Services.ListControllable(l.ctx)
	if err != nil {
		return nil, serviceError(err)
	}
	ids := make([]string, len(rows))
	for i := range rows {
		ids[i] = rows[i].ServiceID
	}
	states, err := l.svcCtx.Statuses.List(l.ctx, ids)
	if err != nil {
		return nil, serviceError(err)
	}
	list := &pb.ToolList{}
	for _, row := range rows {
		state := states[row.ServiceID]
		if state == nil || len(state.Capabilities) == 0 {
			continue
		}
		list.Items = append(list.Items, &pb.ServiceTools{
			ServiceId: row.ServiceID, ServiceName: row.ServiceName, Capabilities: state.Capabilities,
		})
	}
	return list, nil
}
