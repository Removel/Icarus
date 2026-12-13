package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/proxypb"

	"github.com/zeromicro/go-zero/core/logx"
)

type DeleteRuleLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewDeleteRuleLogic(ctx context.Context, svcCtx *svc.ServiceContext) *DeleteRuleLogic {
	return &DeleteRuleLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

func (l *DeleteRuleLogic) DeleteRule(in *proxypb.RuleKey) (*proxypb.Empty, error) {
	if err := requireUser(l.ctx, l.svcCtx.Access); err != nil {
		return nil, err
	}
	return result(l.svcCtx.Rules.Delete(l.ctx, in.Action))
}
