package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/proxypb"

	"github.com/zeromicro/go-zero/core/logx"
)

type UpdateRuleLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewUpdateRuleLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UpdateRuleLogic {
	return &UpdateRuleLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

func (l *UpdateRuleLogic) UpdateRule(in *proxypb.Rule) (*proxypb.Empty, error) {
	if err := requireUser(l.ctx, l.svcCtx.Access); err != nil {
		return nil, err
	}
	return result(l.svcCtx.Rules.Update(l.ctx, fromMessage(in)))
}
