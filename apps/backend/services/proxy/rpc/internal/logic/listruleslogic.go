package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/proxypb"

	"github.com/zeromicro/go-zero/core/logx"
)

type ListRulesLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewListRulesLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListRulesLogic {
	return &ListRulesLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

// 规则管理仅对 User 开放，凭据通过 gRPC Metadata 传递。
func (l *ListRulesLogic) ListRules(in *proxypb.Empty) (*proxypb.RuleList, error) {
	if err := requireUser(l.ctx, l.svcCtx.Access); err != nil {
		return nil, err
	}
	out := &proxypb.RuleList{}
	for _, r := range l.svcCtx.Rules.List() {
		out.Items = append(out.Items, toMessage(r))
	}
	return out, nil
}
