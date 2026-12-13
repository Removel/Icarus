// Code scaffolded by goctl. Safe to edit.
// goctl 1.11.0

package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/api/internal/types"
	am "github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/agentmanage"
)

type PairLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPairLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PairLogic {
	return &PairLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *PairLogic) Pair(req *types.PairRequest) (*types.PairResponse, error) {
	ctx := common.ServiceContext(l.ctx, l.svcCtx.ManagerKey)
	l.svcCtx.Lifecycle.Lock()
	defer l.svcCtx.Lifecycle.Unlock()
	res, err := l.svcCtx.Manager.Pair(ctx, &am.PairRequest{
		DeviceId: req.DeviceID,
		Name:     req.Name,
		Endpoint: req.Endpoint,
		PairKey:  req.PairKey,
	})
	if err != nil {
		return &types.PairResponse{Meta: meta(err)}, nil
	}
	out := &types.PairResponse{Meta: afterChange(ctx, l.svcCtx, req.DeviceID)}
	if out.Code == 0 {
		out.Data = &types.PairResult{AgentKey: res.AgentKey}
	}
	return out, nil
}
