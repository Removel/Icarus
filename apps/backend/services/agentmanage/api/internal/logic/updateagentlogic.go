// Code scaffolded by goctl. Safe to edit.
// goctl 1.11.0

package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/agentmanage/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/api/internal/types"
	am "github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/agentmanage"
)

type UpdateAgentLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUpdateAgentLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UpdateAgentLogic {
	return &UpdateAgentLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *UpdateAgentLogic) UpdateAgent(req *types.UpdateRequest) (*types.EmptyResponse, error) {
	ctx, err := management(l.ctx, l.svcCtx)
	if err != nil {
		return nil, err
	}
	_, err = l.svcCtx.Manager.UpdateAgent(ctx, &am.UpdateRequest{
		DeviceId: req.DeviceID,
		Name:     req.Name,
		Endpoint: req.Endpoint,
	})
	return &types.EmptyResponse{Meta: meta(err)}, nil
}
