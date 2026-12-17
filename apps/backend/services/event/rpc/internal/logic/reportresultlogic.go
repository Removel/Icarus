package logic

import (
	"context"

	pb "github.com/Removel/Icarus/apps/backend/services/event/rpc/eventpb"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/envelope"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/svc"
	sm "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

type ReportResultLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewReportResultLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ReportResultLogic {
	return &ReportResultLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *ReportResultLogic) ReportResult(in *pb.EventResult) (*pb.Empty, error) {
	identity, err := verify(l.ctx, l.svcCtx.Services, sm.KeyType_KEY_TYPE_SERVICE)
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
	// 目标一经绑定不可更换，结果可能早于投递确认到达。
	if row.TargetServiceID == nil || *row.TargetServiceID != identity.ServiceId {
		return nil, status.Error(codes.PermissionDenied, "仅事件投递目标可回调")
	}
	if err := envelope.ValidateResult(in); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	if in.EventId != id {
		in = proto.CloneOf(in)
		in.EventId = id
	}
	if err := l.svcCtx.Events.UpdateResult(l.ctx, in); err != nil {
		return nil, storageError(err)
	}
	return &pb.Empty{}, nil
}
