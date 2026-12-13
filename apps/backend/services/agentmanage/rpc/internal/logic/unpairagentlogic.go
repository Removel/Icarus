package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/agentmanagepb"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/internal/svc"
)

type UnpairAgentLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUnpairAgentLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UnpairAgentLogic {
	return &UnpairAgentLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *UnpairAgentLogic) UnpairAgent(in *agentmanagepb.AgentRequest) (*agentmanagepb.Empty, error) {
	id, err := deviceID(in.DeviceId)
	if err != nil {
		return nil, err
	}
	return changed(l.svcCtx.Instances.Delete(l.ctx, id))
}
