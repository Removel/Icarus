package logic

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	"google.golang.org/protobuf/proto"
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
		Kind: in.Kind, Priority: in.Priority, Sender: in.Sender, Content: in.Content, UserId: in.UserId,
		Metadata: in.Metadata, OccurredAt: in.GetOccurredAt(), WorkspaceKey: in.WorkspaceKey,
		SessionId: in.SessionId, SubmissionId: in.SubmissionId, Resources: in.Resources, RequestOptions: in.RequestOptions,
	}
	if event.Kind == "" {
		event.Kind = "observation"
	}
	if event.Kind == "chat" {
		if kind != "user" || identity.ServiceName != "webui" {
			return nil, status.Error(codes.PermissionDenied, "仅 WebUI 用户可上报聊天事件")
		}
		event.Sender = identity.ServiceName
		if event.Priority == "" {
			event.Priority = "urgent"
		}
	} else if event.Priority == "" {
		event.Priority = "normal"
	}
	if in.OccurredAt == nil {
		event.OccurredAt = received.Format(time.RFC3339Nano)
	}
	if err := envelope.Validate(event); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	if event.Kind == "chat" {
		// 请求指纹排除服务端生成的 ID 和接收时间，保留显式指定的选项及资源顺序。
		input := proto.CloneOf(event)
		input.EventId, input.OccurredAt = "", in.GetOccurredAt()
		encoded, err := (proto.MarshalOptions{Deterministic: true}).Marshal(input)
		if err != nil {
			return nil, status.Error(codes.InvalidArgument, "聊天参数无效")
		}
		sum := sha256.Sum256(encoded)
		fingerprint := hex.EncodeToString(sum[:])
		row, err := l.svcCtx.Events.ReserveChat(l.ctx, event, fingerprint)
		if err != nil {
			return nil, storageError(err)
		}
		if row.RequestHash == nil || *row.RequestHash != fingerprint {
			return nil, status.Error(codes.AlreadyExists, "提交标识已用于不同的请求")
		}
		if row.QueuedAt != nil || row.TargetServiceID != nil || row.DeliveryStatus != "pending" {
			return &pb.ReportEventResponse{EventId: row.EventID}, nil
		}
		event.EventId, event.OccurredAt = row.EventID, row.OccurredAt.UTC().Format(time.RFC3339Nano)
	}
	data, err := (protojson.MarshalOptions{UseProtoNames: true, EmitDefaultValues: true}).Marshal(event)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "事件序列化失败")
	}
	subject := l.svcCtx.QueueConfig.Subject
	if event.Priority == "urgent" {
		subject = l.svcCtx.QueueConfig.UrgentSubject
	}
	if _, err := l.svcCtx.Queue.Publish(l.ctx, subject, event.EventId, data); err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return nil, status.FromContextError(err).Err()
		}
		return nil, status.Error(codes.Unavailable, "事件入队未获确认")
	}
	if event.Kind == "chat" {
		if err := l.svcCtx.Events.MarkQueued(l.ctx, event.EventId); err != nil {
			return nil, storageError(err)
		}
	}
	return &pb.ReportEventResponse{EventId: event.EventId}, nil
}
