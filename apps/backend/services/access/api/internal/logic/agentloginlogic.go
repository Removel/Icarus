package logic

import (
	"context"
	"strings"

	"github.com/Removel/Icarus/apps/backend/services/access/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/access/api/internal/types"
	"github.com/Removel/Icarus/apps/backend/services/access/api/internal/utils"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/access"
)

type AgentLoginLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAgentLoginLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AgentLoginLogic {
	return &AgentLoginLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *AgentLoginLogic) AgentLogin(req *types.AgentLoginRequest) (*types.LoginResponse, error) {
	return utils.LoginResponse(l.svcCtx.Access.AgentLogin(l.ctx, &access.AgentLoginRequest{
		AgentKey: req.AgentKey, DeviceId: strings.ToLower(req.DeviceID),
	}))
}
