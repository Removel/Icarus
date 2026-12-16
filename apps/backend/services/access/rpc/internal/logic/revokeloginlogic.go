package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/accesspb"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/svc"
)

func init() {
	loginValidator.RegisterStructValidationMapRules(map[string]string{
		"DeviceId": "required,uuid4_rfc4122",
	}, accesspb.RevokeLoginRequest{})
}

type RevokeLoginLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewRevokeLoginLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RevokeLoginLogic {
	return &RevokeLoginLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *RevokeLoginLogic) RevokeLogin(in *accesspb.RevokeLoginRequest) (*accesspb.EmptyResponse, error) {
	current, ok := common.LoginFromContext(l.ctx)
	if !ok || !current.AllowControl {
		return &accesspb.EmptyResponse{Code: 100007, Message: "无权执行此操作"}, nil
	}
	if err := loginValidator.Struct(in); err != nil {
		code, message := common.ValidationFailure(err)
		return &accesspb.EmptyResponse{Code: code, Message: message}, nil
	}
	if err := l.svcCtx.Sessions.RevokeSession(l.ctx, in.DeviceId); err != nil {
		code, message := storageFailure(err)
		return &accesspb.EmptyResponse{Code: code, Message: message}, nil
	}
	return &accesspb.EmptyResponse{Message: "success"}, nil
}
