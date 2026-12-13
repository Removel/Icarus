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

type ListRulesLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListRulesLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListRulesLogic {
	return &ListRulesLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ListRulesLogic) ListRules() (resp *types.ListResponse, err error) {
	res, err := l.svcCtx.Proxy.ListRules(l.ctx, &proxy.Empty{})
	if err != nil {
		return nil, err
	}
	data := &types.RuleList{Items: make([]types.Rule, 0, len(res.Items))}
	for _, r := range res.Items {
		data.Items = append(data.Items, ruleResponse(r))
	}
	return &types.ListResponse{ResponseMeta: types.ResponseMeta{Message: "success"}, Data: data}, nil
}
