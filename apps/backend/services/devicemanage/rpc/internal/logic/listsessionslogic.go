package logic

import (
	"context"

	pb "github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanagepb"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/svc"
)

type ListSessionsLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListSessionsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListSessionsLogic {
	return &ListSessionsLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *ListSessionsLogic) ListSessions(_ *pb.Empty) (*pb.SessionList, error) {
	sessions, err := l.svcCtx.Devices.ListSessions(l.ctx)
	if err != nil {
		return nil, storageError(err)
	}
	items := make([]*pb.Session, len(sessions))
	for i := range sessions {
		items[i] = sessionView(&sessions[i])
	}
	return &pb.SessionList{Items: items}, nil
}
