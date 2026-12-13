package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/access/rpc/accesspb"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/svc"
)

type InvalidateAgentLoginLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewInvalidateAgentLoginLogic(ctx context.Context, svcCtx *svc.ServiceContext) *InvalidateAgentLoginLogic {
	return &InvalidateAgentLoginLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *InvalidateAgentLoginLogic) InvalidateAgentLogin(in *accesspb.InvalidateAgentLoginRequest) (*accesspb.EmptyResponse, error) {
	if loginValidator.Var(in.DeviceId, "uuid4_rfc4122") != nil {
		return &accesspb.EmptyResponse{Code: 100001, Message: "参数错误"}, nil
	}
	if err := l.svcCtx.LoginModel.InvalidateAgentLogin(l.ctx, in.DeviceId); err != nil {
		code, msg := storageFailure(err)
		return &accesspb.EmptyResponse{Code: code, Message: msg}, nil
	}
	return &accesspb.EmptyResponse{Message: "success"}, nil
}
