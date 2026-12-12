package logic

import (
	"context"
	"crypto/rand"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/accesspb"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/svc"
)

type IssuePairKeyLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewIssuePairKeyLogic(ctx context.Context, svcCtx *svc.ServiceContext) *IssuePairKeyLogic {
	return &IssuePairKeyLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *IssuePairKeyLogic) IssuePairKey(_ *accesspb.IssuePairKeyRequest) (*accesspb.PairKeyResponse, error) {
	identity, ok := common.LoginFromContext(l.ctx)
	if !ok || identity.IdentityType != "user" {
		return &accesspb.PairKeyResponse{Code: 100007, Message: "无权执行此操作"}, nil
	}
	key := rand.Text()
	if err := l.svcCtx.LoginModel.SetPairKey(l.ctx, key); err != nil {
		code, message := storageFailure(err)
		return &accesspb.PairKeyResponse{Code: code, Message: message}, nil
	}
	return &accesspb.PairKeyResponse{Message: "success", Data: &accesspb.PairKey{
		PairKey: key, ExpiresIn: int64(model.PairKeyTTL.Seconds()),
	}}, nil
}
