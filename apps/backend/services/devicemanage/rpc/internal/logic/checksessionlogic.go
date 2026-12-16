package logic

import (
	"context"

	pb "github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanagepb"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/svc"
)

type CheckSessionLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewCheckSessionLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CheckSessionLogic {
	return &CheckSessionLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *CheckSessionLogic) CheckSession(in *pb.CheckSessionRequest) (*pb.Session, error) {
	id, err := deviceID(in.DeviceId)
	if err != nil {
		return nil, err
	}
	if err := sessionHash(in.AccessKeyHash); err != nil {
		return nil, err
	}
	session, err := l.svcCtx.Devices.CheckSession(l.ctx, id, in.AccessKeyHash)
	if err != nil {
		return nil, storageError(err)
	}
	return sessionView(session), nil
}
