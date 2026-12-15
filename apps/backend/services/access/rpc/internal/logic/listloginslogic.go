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
	if !ok || !current.AllowControl {
		return &accesspb.LoginListResponse{Code: 100007, Message: "无权执行此操作"}, nil
	}
	sessions, err := l.svcCtx.Sessions.ListSessions(l.ctx)
	if err != nil {
		code, message := storageFailure(err)
		return &accesspb.LoginListResponse{Code: code, Message: message}, nil
	}
	items := make([]*accesspb.LoginInfo, len(sessions))
	for i, session := range sessions {
		items[i] = &accesspb.LoginInfo{
			DeviceId: session.DeviceId, IsCurrent: session.DeviceId == current.DeviceID,
			AllowControl: session.AllowControl, LocalAgent: session.LocalAgent,
		}
	}
	return &accesspb.LoginListResponse{Message: "success", Data: &accesspb.LoginList{Items: items}}, nil
}
