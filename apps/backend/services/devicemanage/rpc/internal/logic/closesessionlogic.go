package logic

import (
	"context"

	pb "github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanagepb"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/svc"
)

type CloseSessionLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewCloseSessionLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CloseSessionLogic {
	return &CloseSessionLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *CloseSessionLogic) CloseSession(in *pb.CloseSessionRequest) (*pb.CloseSessionResponse, error) {
	id, err := deviceID(in.DeviceId)
	if err != nil {
		return nil, err
	}
	if err := sessionHash(in.AccessKeyHash); err != nil {
		return nil, err
	}
	closed, err := l.svcCtx.Devices.CloseSession(l.ctx, id, in.AccessKeyHash)
	if err != nil {
		return nil, storageError(err)
	}
	return &pb.CloseSessionResponse{Closed: closed}, nil
}
