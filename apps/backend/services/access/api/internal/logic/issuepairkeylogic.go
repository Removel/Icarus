package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/access/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/access/api/internal/types"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/access"
)

type IssuePairKeyLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewIssuePairKeyLogic(ctx context.Context, svcCtx *svc.ServiceContext) *IssuePairKeyLogic {
	return &IssuePairKeyLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *IssuePairKeyLogic) IssuePairKey() (*types.PairKeyResponse, error) {
	res, err := l.svcCtx.Access.IssuePairKey(l.ctx, &access.IssuePairKeyRequest{})
	if err != nil {
		return nil, err
	}
	resp := &types.PairKeyResponse{ResponseMeta: types.ResponseMeta{Code: res.Code, Message: res.Message}}
	if res.Code == 0 && res.Data != nil {
		resp.Data = &types.PairKey{PairKey: res.Data.PairKey, ExpiresIn: res.Data.ExpiresIn}
	}
	return resp, nil
}
