package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/accesspb"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/svc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type CheckLoginLogic struct {
	ctx context.Context
}

func NewCheckLoginLogic(ctx context.Context, _ *svc.ServiceContext) *CheckLoginLogic {
	return &CheckLoginLogic{ctx: ctx}
}

func (l *CheckLoginLogic) CheckLogin(_ *accesspb.CheckLoginRequest) (*accesspb.CheckLoginResponse, error) {
	identity, ok := common.LoginFromContext(l.ctx)
	if !ok {
		return nil, status.Error(codes.Unauthenticated, "未认证或凭据无效")
	}
	return &accesspb.CheckLoginResponse{AllowControl: identity.AllowControl, LocalAgent: identity.LocalAgent}, nil
}
