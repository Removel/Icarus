// Code scaffolded by goctl. Safe to edit.
// goctl 1.11.0

package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/agentmanage/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/api/internal/types"
	am "github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/agentmanage"
)

type GetAgentLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewGetAgentLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetAgentLogic {
	return &GetAgentLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *GetAgentLogic) GetAgent(req *types.AgentRequest) (*types.AgentResponse, error) {
	ctx, err := management(l.ctx, l.svcCtx)
	if err != nil {
		return nil, err
	}
	res, err := l.svcCtx.Manager.GetAgent(ctx, &am.AgentRequest{DeviceId: req.DeviceID})
	out := &types.AgentResponse{Meta: meta(err)}
	if err == nil {
		a := view(res)
		out.Data = &a
	}
	return out, nil
}
