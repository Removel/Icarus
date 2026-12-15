package logic

import (
	"context"
	"errors"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/access/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/access/api/internal/types"
	"github.com/Removel/Icarus/apps/backend/services/access/api/internal/utils"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/access"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type LogoutLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewLogoutLogic(ctx context.Context, svcCtx *svc.ServiceContext) *LogoutLogic {
	return &LogoutLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *LogoutLogic) Logout() (*types.EmptyResponse, error) {
	res, err := l.svcCtx.Access.Logout(l.ctx, &access.LogoutRequest{})
	if errors.Is(err, status.Error(codes.Unauthenticated, common.ErrLoginExpired.Error())) {
		return &types.EmptyResponse{ResponseMeta: types.ResponseMeta{Code: 100006, Message: common.ErrLoginExpired.Error()}}, nil
	}
	return utils.EmptyResponse(res, err)
}
