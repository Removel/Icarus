package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/agentmanagepb"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/internal/svc"
)

type GetAgentLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewGetAgentLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetAgentLogic {
	return &GetAgentLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *GetAgentLogic) GetAgent(in *agentmanagepb.AgentRequest) (*agentmanagepb.Agent, error) {
	i, err := lookup(l.ctx, l.svcCtx, in.DeviceId)
	if err != nil {
		return nil, err
	}
	return summary(*i), nil
}
