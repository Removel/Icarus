package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/agentmanagepb"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/internal/svc"
)

type ListAgentsLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListAgentsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListAgentsLogic {
	return &ListAgentsLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *ListAgentsLogic) ListAgents(in *agentmanagepb.Empty) (*agentmanagepb.AgentList, error) {
	rows, err := l.svcCtx.Instances.List(l.ctx)
	if err != nil {
		return nil, storageError(err)
	}
	out := &agentmanagepb.AgentList{}
	for _, i := range rows {
		out.Items = append(out.Items, summary(i))
	}
	return out, nil
}
