package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/access/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/access/api/internal/types"
	"github.com/Removel/Icarus/apps/backend/services/access/api/internal/utils"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/access"
)

type LogoutLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewLogoutLogic(ctx context.Context, svcCtx *svc.ServiceContext) *LogoutLogic {
	return &LogoutLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *LogoutLogic) Logout() (*types.EmptyResponse, error) {
	return utils.EmptyResponse(l.svcCtx.Access.Logout(l.ctx, &access.LogoutRequest{}))
}
