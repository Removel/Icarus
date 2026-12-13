package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/proxypb"

	"github.com/zeromicro/go-zero/core/logx"
)

type SetRuleEnabledLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewSetRuleEnabledLogic(ctx context.Context, svcCtx *svc.ServiceContext) *SetRuleEnabledLogic {
	return &SetRuleEnabledLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

func (l *SetRuleEnabledLogic) SetRuleEnabled(in *proxypb.EnabledRequest) (*proxypb.Empty, error) {
	if err := requireUser(l.ctx, l.svcCtx.Access); err != nil {
		return nil, err
	}
	return result(l.svcCtx.Rules.SetEnabled(l.ctx, in.Action, in.Enabled))
}
