// Code scaffolded by goctl. Safe to edit.
// goctl 1.11.0

package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/agentmanage/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/api/internal/types"
	am "github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/agentmanage"
)

type ListAgentsLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListAgentsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListAgentsLogic {
	return &ListAgentsLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *ListAgentsLogic) ListAgents() (*types.ListResponse, error) {
	ctx, err := management(l.ctx, l.svcCtx)
	if err != nil {
		return nil, err
	}
	res, err := l.svcCtx.Manager.ListAgents(ctx, &am.Empty{})
	out := &types.ListResponse{Meta: meta(err)}
	if err == nil {
		out.Data = &types.AgentList{Items: make([]types.Agent, 0, len(res.Items))}
		for _, r := range res.Items {
			out.Data.Items = append(out.Data.Items, view(r))
		}
	}
	return out, nil
}
