// Code scaffolded by goctl. Safe to edit.
// goctl 1.11.0

package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/devicemanage/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/api/internal/types"
	dm "github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanage"
)

type IssuePairCodeLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewIssuePairCodeLogic(ctx context.Context, svcCtx *svc.ServiceContext) *IssuePairCodeLogic {
	return &IssuePairCodeLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *IssuePairCodeLogic) IssuePairCode() (*types.PairCodeResponse, error) {
	ctx, err := management(l.ctx, l.svcCtx)
	if err != nil {
		return nil, err
	}
	key, err := l.svcCtx.Manager.IssuePairCode(ctx, &dm.Empty{})
	if err != nil {
		return &types.PairCodeResponse{Meta: meta(err)}, nil
	}
	return &types.PairCodeResponse{Meta: meta(nil), Data: &types.PairCode{PairCode: key.PairCode, ExpiresIn: key.ExpiresIn}}, nil
}
