package logic

import (
	"context"
	"strings"

	"github.com/Removel/Icarus/apps/backend/services/access/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/access/api/internal/types"
	"github.com/Removel/Icarus/apps/backend/services/access/api/internal/utils"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/access"
)

type PairLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPairLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PairLogic {
	return &PairLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *PairLogic) Pair(req *types.PairRequest) (*types.LoginResponse, error) {
	return utils.LoginResponse(l.svcCtx.Access.Pair(l.ctx, &access.PairRequest{
		PairKey:  req.PairKey,
		DeviceId: strings.ToLower(req.DeviceID),
	}))
}
