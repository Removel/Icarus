// Code scaffolded by goctl. Safe to edit.
// goctl 1.11.0

package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/agentmanage/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/api/internal/types"
	am "github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/agentmanage"
)

type UnpairAgentLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUnpairAgentLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UnpairAgentLogic {
	return &UnpairAgentLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *UnpairAgentLogic) UnpairAgent(req *types.AgentRequest) (*types.EmptyResponse, error) {
	ctx, err := management(l.ctx, l.svcCtx)
	if err != nil {
		return nil, err
	}
	l.svcCtx.Lifecycle.Lock()
	defer l.svcCtx.Lifecycle.Unlock()
	_, err = l.svcCtx.Manager.UnpairAgent(ctx, &am.AgentRequest{DeviceId: req.DeviceID})
	if err != nil {
		return &types.EmptyResponse{Meta: meta(err)}, nil
	}
	return &types.EmptyResponse{Meta: afterChange(ctx, l.svcCtx, req.DeviceID)}, nil
}
