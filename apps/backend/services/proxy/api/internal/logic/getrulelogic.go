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

type GetRuleLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewGetRuleLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetRuleLogic {
	return &GetRuleLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *GetRuleLogic) GetRule(req *types.RuleKey) (resp *types.RuleResponse, err error) {
	res, err := l.svcCtx.Proxy.GetRule(l.ctx, &proxy.RuleKey{Action: req.Action})
	if err != nil {
		return nil, err
	}
	data := ruleResponse(res)
	return &types.RuleResponse{ResponseMeta: types.ResponseMeta{Message: "success"}, Data: &data}, nil
}
