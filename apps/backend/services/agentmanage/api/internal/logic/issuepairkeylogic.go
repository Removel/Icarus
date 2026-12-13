// Code scaffolded by goctl. Safe to edit.
// goctl 1.11.0

package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/agentmanage/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/api/internal/types"
	am "github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/agentmanage"
)

type IssuePairKeyLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewIssuePairKeyLogic(ctx context.Context, svcCtx *svc.ServiceContext) *IssuePairKeyLogic {
	return &IssuePairKeyLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *IssuePairKeyLogic) IssuePairKey() (*types.PairKeyResponse, error) {
	ctx, err := management(l.ctx, l.svcCtx)
	if err != nil {
		return nil, err
	}
	key, err := l.svcCtx.Manager.IssuePairKey(ctx, &am.Empty{})
	if err != nil {
		return &types.PairKeyResponse{Meta: meta(err)}, nil
	}
	return &types.PairKeyResponse{Meta: meta(nil), Data: &types.PairKey{PairKey: key.PairKey, ExpiresIn: key.ExpiresIn}}, nil
}
