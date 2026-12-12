package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/accesspb"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/svc"
)

func init() {
	loginValidator.RegisterStructValidationMapRules(map[string]string{
		"PairKey":  "required,notblank",
		"DeviceId": "required,uuid4_rfc4122",
	}, accesspb.PairRequest{})
}

type PairLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPairLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PairLogic {
	return &PairLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *PairLogic) Pair(in *accesspb.PairRequest) (*accesspb.LoginResponse, error) {
	if err := loginValidator.Struct(in); err != nil {
		code, message := common.ValidationFailure(err)
		return &accesspb.LoginResponse{Code: code, Message: message}, nil
	}
	key := newAccessKey()
	ok, err := l.svcCtx.LoginModel.PairAgent(l.ctx, in.PairKey, in.DeviceId, key)
	if err != nil {
		return loginStorageError(err), nil
	}
	if !ok {
		return &accesspb.LoginResponse{Code: 100006, Message: "配对密钥无效或已过期"}, nil
	}
	return &accesspb.LoginResponse{Message: "success", Data: &accesspb.LoginResult{AccessKey: key}}, nil
}
