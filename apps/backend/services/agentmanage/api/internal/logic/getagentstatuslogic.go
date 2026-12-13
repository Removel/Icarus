// Code scaffolded by goctl. Safe to edit.
// goctl 1.11.0

package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/agentmanage/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/api/internal/types"
	am "github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/agentmanage"
)

type GetAgentStatusLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewGetAgentStatusLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetAgentStatusLogic {
	return &GetAgentStatusLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *GetAgentStatusLogic) GetAgentStatus(req *types.AgentRequest) (*types.StatusResponse, error) {
	ctx, err := management(l.ctx, l.svcCtx)
	if err != nil {
		return nil, err
	}
	res, err := l.svcCtx.Manager.GetAgentStatus(ctx, &am.AgentRequest{DeviceId: req.DeviceID})
	out := &types.StatusResponse{Meta: meta(err)}
	if err == nil {
		out.Data = &types.AgentStatus{
			Reachable:      res.Reachable,
			Runtime:        res.Runtime,
			WorkState:      res.WorkState,
			ActiveTasks:    res.ActiveTasks,
			QueuedTasks:    res.QueuedTasks,
			ActiveSessions: res.ActiveSessions,
			Version:        res.Version,
			Platform:       res.Platform,
		}
	}
	return out, nil
}
