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

type DeleteRuleLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewDeleteRuleLogic(ctx context.Context, svcCtx *svc.ServiceContext) *DeleteRuleLogic {
	return &DeleteRuleLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *DeleteRuleLogic) DeleteRule(req *types.RuleKey) (resp *types.EmptyResponse, err error) {
	return emptyResponse(l.svcCtx.Proxy.DeleteRule(l.ctx, &proxy.RuleKey{Action: req.Action}))
}
