package logic

import (
	"context"

	pb "github.com/Removel/Icarus/apps/backend/services/event/rpc/eventpb"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/svc"
	sm "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type ListEventsLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListEventsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListEventsLogic {
	return &ListEventsLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *ListEventsLogic) ListEvents(in *pb.ListEventsRequest) (*pb.EventList, error) {
	identity, err := verify(l.ctx, l.svcCtx.Services, sm.KeyType_KEY_TYPE_USER)
	if err != nil {
		return nil, err
	}
	if in == nil || in.Page < 0 || in.PageSize < 0 || in.PageSize > 100 {
		return nil, status.Error(codes.InvalidArgument, "分页参数无效，每页最多 100 条")
	}
	// 观测事件允许跨来源查询；聊天可见范围在存储层与查询条件取交集。
	filter := &pb.ListEventsRequest{Page: in.Page, PageSize: in.PageSize, DeliveryStatus: in.DeliveryStatus, Status: in.Status}
	if in.ServiceId != nil {
		id, err := parseID(*in.ServiceId)
		if err != nil {
			return nil, err
		}
		filter.ServiceId = &id
	}
	if in.DeliveryStatus != nil {
		switch *in.DeliveryStatus {
		case model.DeliveryPending, model.DeliveryDelivered, model.DeliveryFailed:
		default:
			return nil, status.Error(codes.InvalidArgument, "投递状态无效")
		}
	}
	if in.Status != nil {
		switch *in.Status {
		case "in_progress", "blocked", "waiting_approval", "completed":
		default:
			return nil, status.Error(codes.InvalidArgument, "处理状态无效")
		}
	}
	rows, total, err := l.svcCtx.Events.List(l.ctx, filter, identity.ServiceId)
	if err != nil {
		return nil, storageError(err)
	}
	items := make([]*pb.EventDetail, len(rows))
	for i := range rows {
		items[i] = detail(&rows[i])
	}
	return &pb.EventList{Items: items, Total: total}, nil
}
