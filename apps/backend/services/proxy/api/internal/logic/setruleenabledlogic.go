// Code scaffolded by goctl. Safe to edit.
// goctl 1.11.0

package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/proxy/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/proxy/api/internal/types"
	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/proxy"

	"github.com/zeromicro/go-zero/core/logx"
)

type SetRuleEnabledLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewSetRuleEnabledLogic(ctx context.Context, svcCtx *svc.ServiceContext) *SetRuleEnabledLogic {
	return &SetRuleEnabledLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *SetRuleEnabledLogic) SetRuleEnabled(req *types.EnabledRequest) (resp *types.EmptyResponse, err error) {
	return emptyResponse(l.svcCtx.Proxy.SetRuleEnabled(l.ctx, &proxy.EnabledRequest{Action: req.Action, Enabled: req.Enabled}))
}
