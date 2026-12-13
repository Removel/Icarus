package logic

import (
	"context"
	"time"

	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/agentmanagepb"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/internal/svc"
)

type IssuePairKeyLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewIssuePairKeyLogic(ctx context.Context, svcCtx *svc.ServiceContext) *IssuePairKeyLogic {
	return &IssuePairKeyLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *IssuePairKeyLogic) IssuePairKey(in *agentmanagepb.Empty) (*agentmanagepb.PairKey, error) {
	key, err := l.svcCtx.Pairs.Issue(l.ctx)
	if err != nil {
		return nil, storageError(err)
	}
	return &agentmanagepb.PairKey{PairKey: key, ExpiresIn: int32(model.PairTTL / time.Second)}, nil
}
