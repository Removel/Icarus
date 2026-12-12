package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/accesspb"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/svc"
)

type LogoutLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewLogoutLogic(ctx context.Context, svcCtx *svc.ServiceContext) *LogoutLogic {
	return &LogoutLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *LogoutLogic) Logout(_ *accesspb.LogoutRequest) (*accesspb.EmptyResponse, error) {
	identity, ok := common.LoginFromContext(l.ctx)
	if !ok {
		return &accesspb.EmptyResponse{Code: 100006, Message: "未认证或凭据无效"}, nil
	}
	deleted, err := l.svcCtx.LoginModel.DeleteLogin(l.ctx, identity.IdentityType, identity.DeviceID, identity.AccessKey())
	if err != nil {
		code, message := storageFailure(err)
		return &accesspb.EmptyResponse{Code: code, Message: message}, nil
	}
	if !deleted {
		return &accesspb.EmptyResponse{Code: 100006, Message: "未认证或凭据无效"}, nil
	}
	return &accesspb.EmptyResponse{Message: "success"}, nil
}
