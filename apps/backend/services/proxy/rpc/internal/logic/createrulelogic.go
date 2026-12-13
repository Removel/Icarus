package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/proxypb"

	"github.com/zeromicro/go-zero/core/logx"
)

type CreateRuleLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewCreateRuleLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CreateRuleLogic {
	return &CreateRuleLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

func (l *CreateRuleLogic) CreateRule(in *proxypb.Rule) (*proxypb.Empty, error) {
	if err := requireUser(l.ctx, l.svcCtx.Access); err != nil {
		return nil, err
	}
	return result(l.svcCtx.Rules.Create(l.ctx, fromMessage(in)))
}
