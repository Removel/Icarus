package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/access/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/access/api/internal/types"
	"github.com/Removel/Icarus/apps/backend/services/access/api/internal/utils"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/access"
)

type RevokeLoginLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewRevokeLoginLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RevokeLoginLogic {
	return &RevokeLoginLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *RevokeLoginLogic) RevokeLogin(req *types.RevokeLoginRequest) (*types.EmptyResponse, error) {
	return utils.EmptyResponse(l.svcCtx.Access.RevokeLogin(l.ctx, &access.RevokeLoginRequest{
		IdentityType: req.IdentityType,
		DeviceId:     req.DeviceID,
	}))
}
