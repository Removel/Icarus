package logic

import (
	"context"
	"errors"
	"time"

	pb "github.com/Removel/Icarus/apps/backend/services/event/rpc/eventpb"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/envelope"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/svc"
	sm "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
)

type ReportEventLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewReportEventLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ReportEventLogic {
	return &ReportEventLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *ReportEventLogic) ReportEvent(in *pb.ReportEventRequest) (*pb.ReportEventResponse, error) {
	received := time.Now().UTC()
	identity, err := verify(l.ctx, l.svcCtx.Services, sm.KeyType_KEY_TYPE_SERVICE, sm.KeyType_KEY_TYPE_USER)
	if err != nil {
		return nil, err
	}
	var kind string
	switch identity.GetKeyType() {
	case sm.KeyType_KEY_TYPE_SERVICE:
		kind = "service"
	case sm.KeyType_KEY_TYPE_USER:
		kind = "user"
	default:
		return nil, status.Error(codes.PermissionDenied, "凭据类型不允许上报事件")
	}
	if in == nil {
		return nil, status.Error(codes.InvalidArgument, "缺少事件内容")
	}
	event := &pb.IncomingEvent{
		EventId: uuid.NewString(), ServiceId: identity.ServiceId, Source: identity.ServiceName, IdentityType: kind,
		Priority: in.GetPriority(), Sender: in.GetSender(), Content: in.GetContent(), UserId: in.UserId,
		Metadata: in.GetMetadata(), OccurredAt: in.GetOccurredAt(),
	}
	if event.Priority == "" {
		event.Priority = "normal"
	}
	if in.OccurredAt == nil {
		event.OccurredAt = received.Format(time.RFC3339Nano)
	}
	if err := envelope.Validate(event); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	data, err := (protojson.MarshalOptions{UseProtoNames: true, EmitDefaultValues: true}).Marshal(event)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "事件序列化失败")
	}
	if _, err := l.svcCtx.Queue.Publish(l.ctx, l.svcCtx.QueueConfig.Subject, event.EventId, data); err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return nil, status.FromContextError(err).Err()
		}
		return nil, status.Error(codes.Unavailable, "事件入队未获确认")
	}
	return &pb.ReportEventResponse{EventId: event.EventId}, nil
}
