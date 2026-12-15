package logic

import (
	"context"
	"time"

	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanagepb"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/svc"
)

type IssuePairCodeLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewIssuePairCodeLogic(ctx context.Context, svcCtx *svc.ServiceContext) *IssuePairCodeLogic {
	return &IssuePairCodeLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *IssuePairCodeLogic) IssuePairCode(in *devicemanagepb.Empty) (*devicemanagepb.PairCode, error) {
	key, err := l.svcCtx.Pairs.Issue(l.ctx)
	if err != nil {
		return nil, storageError(err)
	}
	return &devicemanagepb.PairCode{PairCode: key, ExpiresIn: int32(model.PairTTL / time.Second)}, nil
}
