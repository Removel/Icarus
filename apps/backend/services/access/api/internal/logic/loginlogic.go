package logic

import (
	"context"
	"strings"

	"github.com/Removel/Icarus/apps/backend/services/access/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/access/api/internal/types"
	"github.com/Removel/Icarus/apps/backend/services/access/api/internal/utils"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/access"
)

type LoginLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewLoginLogic(ctx context.Context, svcCtx *svc.ServiceContext) *LoginLogic {
	return &LoginLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *LoginLogic) Login(req *types.LoginRequest) (*types.LoginResponse, error) {
	return utils.LoginResponse(l.svcCtx.Access.Login(l.ctx, &access.LoginRequest{
		Username:   req.Username,
		Password:   req.Password,
		DeviceId:   strings.ToLower(req.DeviceID),
		DeviceName: req.DeviceName,
		LocalAgent: req.LocalAgent,
	}))
}
