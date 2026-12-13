package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/agentmanagepb"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/internal/svc"
)

type UpdateAgentLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUpdateAgentLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UpdateAgentLogic {
	return &UpdateAgentLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *UpdateAgentLogic) UpdateAgent(in *agentmanagepb.UpdateRequest) (*agentmanagepb.Empty, error) {
	i, err := instance(in.DeviceId, in.Name, in.Endpoint, l.svcCtx.Allowed)
	if err != nil {
		return nil, err
	}
	return changed(l.svcCtx.Instances.Update(l.ctx, i))
}
