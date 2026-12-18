package logic

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/Removel/Icarus/apps/backend/common/serviceauth"
	pb "github.com/Removel/Icarus/apps/backend/services/event/rpc/eventpb"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/model"
	sm "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"
)

// 凭据有效性、启用状态和控制权限由 Service Manage 校验，事件接口只限制身份类型。
func verify(ctx context.Context, client sm.ServiceManageClient, allowed ...sm.KeyType) (*sm.ServiceIdentity, error) {
	key, err := serviceauth.Bearer(ctx)
	if err != nil {
		return nil, err
	}
	ctx = metadata.NewOutgoingContext(ctx, metadata.Pairs("authorization", "Bearer "+key))
	identity, err := client.VerifyServiceKey(ctx, &sm.Empty{})
	if err != nil {
		return nil, err
	}
	if !slices.Contains(allowed, identity.GetKeyType()) {
		return nil, status.Error(codes.PermissionDenied, "凭据类型无权访问此接口")
	}
	return identity, nil
}

func parseID(raw string) (string, error) {
	id, err := uuid.Parse(raw)
	if err != nil || len(raw) != 36 || id == uuid.Nil {
		return "", status.Error(codes.InvalidArgument, "无效的 UUID")
	}
	return id.String(), nil
}

func storageError(err error) error {
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		return status.Error(codes.NotFound, "事件不存在")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return status.FromContextError(err).Err()
	default:
		return status.Error(codes.Unavailable, "事件存储暂不可用")
	}
}

func detail(row *model.Event) *pb.EventDetail {
	out := &pb.EventDetail{
		Event: &pb.IncomingEvent{
			EventId: row.EventID, ServiceId: row.ServiceID, Source: row.Source, IdentityType: row.IdentityType,
			Priority: row.Priority, Sender: row.Sender, UserId: row.UserID, Content: row.Content,
			Metadata: row.Metadata, OccurredAt: row.OccurredAt.UTC().Format(time.RFC3339Nano),
		},
		Result: row.Result(), TargetServiceId: row.TargetServiceID, DeliveryStatus: row.DeliveryStatus,
		CreatedAt: row.CreatedAt.UTC().Format(time.RFC3339Nano), UpdatedAt: row.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
	out.Event.Kind = row.Kind
	if row.Kind == "chat" {
		out.Event.WorkspaceKey, out.Event.SessionId, out.Event.SubmissionId = row.WorkspaceKey, row.SessionID, row.SubmissionID
	}
	if row.DeliveredAt != nil {
		out.DeliveredAt = new(row.DeliveredAt.UTC().Format(time.RFC3339Nano))
	}
	if row.CompletedAt != nil {
		out.CompletedAt = new(row.CompletedAt.UTC().Format(time.RFC3339Nano))
	}
	return out
}
