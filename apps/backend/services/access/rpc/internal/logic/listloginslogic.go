package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/accesspb"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/svc"
)

type ListLoginsLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListLoginsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListLoginsLogic {
	return &ListLoginsLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *ListLoginsLogic) ListLogins(_ *accesspb.ListLoginsRequest) (*accesspb.LoginListResponse, error) {
	current, ok := common.LoginFromContext(l.ctx)
	if !ok {
		return &accesspb.LoginListResponse{Code: 100007, Message: "无权执行此操作"}, nil
	}
	logins, err := l.svcCtx.LoginModel.ListLogins(l.ctx)
	if err != nil {
		code, message := storageFailure(err)
		return &accesspb.LoginListResponse{Code: code, Message: message}, nil
	}
	items := make([]*accesspb.LoginInfo, len(logins))
	for i, id := range logins {
		items[i] = &accesspb.LoginInfo{
			DeviceId:  id,
			IsCurrent: id == current.DeviceID,
		}
	}
	return &accesspb.LoginListResponse{Message: "success", Data: &accesspb.LoginList{Items: items}}, nil
}
