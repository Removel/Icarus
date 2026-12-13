package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/accesspb"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/svc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type GetIdentityLogic struct {
	ctx context.Context
}

func NewGetIdentityLogic(ctx context.Context, _ *svc.ServiceContext) *GetIdentityLogic {
	return &GetIdentityLogic{ctx: ctx}
}

func (l *GetIdentityLogic) GetIdentity(_ *accesspb.GetIdentityRequest) (*accesspb.GetIdentityResponse, error) {
	identity, ok := common.LoginFromContext(l.ctx)
	if !ok {
		return nil, status.Error(codes.Unauthenticated, "未认证或凭据无效")
	}
	return &accesspb.GetIdentityResponse{
		IdentityType: identity.IdentityType,
		DeviceId:     identity.DeviceID,
	}, nil
}
