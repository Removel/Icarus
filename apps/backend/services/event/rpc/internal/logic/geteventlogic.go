package logic

import (
	"context"

	pb "github.com/Removel/Icarus/apps/backend/services/event/rpc/eventpb"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/svc"
	sm "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type GetEventLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewGetEventLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetEventLogic {
	return &GetEventLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *GetEventLogic) GetEvent(in *pb.EventRequest) (*pb.EventDetail, error) {
	identity, err := verify(l.ctx, l.svcCtx.Services, sm.KeyType_KEY_TYPE_USER)
	if err != nil {
		return nil, err
	}
	id, err := parseID(in.GetEventId())
	if err != nil {
		return nil, err
	}
	row, err := l.svcCtx.Events.Get(l.ctx, id)
	if err != nil {
		return nil, storageError(err)
	}
	if row.Kind == "chat" && row.ServiceID != identity.ServiceId {
		return nil, status.Error(codes.NotFound, "事件不存在")
	}
	return detail(row), nil
}
