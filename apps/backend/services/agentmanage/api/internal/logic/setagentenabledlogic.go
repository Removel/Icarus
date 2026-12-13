// Code scaffolded by goctl. Safe to edit.
// goctl 1.11.0

package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/agentmanage/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/api/internal/types"
	am "github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/agentmanage"
)

type SetAgentEnabledLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewSetAgentEnabledLogic(ctx context.Context, svcCtx *svc.ServiceContext) *SetAgentEnabledLogic {
	return &SetAgentEnabledLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *SetAgentEnabledLogic) SetAgentEnabled(req *types.EnabledRequest) (*types.EmptyResponse, error) {
	ctx, err := management(l.ctx, l.svcCtx)
	if err != nil {
		return nil, err
	}
	if req.Enabled == nil {
		return &types.EmptyResponse{Meta: types.Meta{Code: 100002, Message: "缺少 enabled"}}, nil
	}
	l.svcCtx.Lifecycle.Lock()
	defer l.svcCtx.Lifecycle.Unlock()
	if *req.Enabled {
		current, err := l.svcCtx.Manager.GetAgent(ctx, &am.AgentRequest{DeviceId: req.DeviceID})
		if err != nil {
			return &types.EmptyResponse{Meta: meta(err)}, nil
		}
		if current.Enabled {
			return &types.EmptyResponse{Meta: meta(nil)}, nil
		}
		if err = invalidate(ctx, l.svcCtx, req.DeviceID); err != nil {
			return &types.EmptyResponse{Meta: meta(err)}, nil
		}
	}
	_, err = l.svcCtx.Manager.SetAgentEnabled(ctx, &am.EnabledRequest{DeviceId: req.DeviceID, Enabled: req.Enabled})
	if err != nil || *req.Enabled {
		return &types.EmptyResponse{Meta: meta(err)}, nil
	}
	return &types.EmptyResponse{Meta: afterChange(ctx, l.svcCtx, req.DeviceID)}, nil
}
