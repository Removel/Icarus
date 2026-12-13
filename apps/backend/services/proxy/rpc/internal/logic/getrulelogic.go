package logic

import (
	"context"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/proxypb"

	"github.com/zeromicro/go-zero/core/logx"
)

type GetRuleLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewGetRuleLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetRuleLogic {
	return &GetRuleLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

func (l *GetRuleLogic) GetRule(in *proxypb.RuleKey) (*proxypb.Rule, error) {
	if err := requireUser(l.ctx, l.svcCtx.Access); err != nil {
		return nil, err
	}
	r, ok := l.svcCtx.Rules.Get(in.Action)
	if !ok {
		return nil, status.Error(codes.NotFound, "接口未注册")
	}
	return toMessage(r), nil
}
