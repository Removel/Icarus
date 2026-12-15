package logic

import (
	"context"

	pb "github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanagepb"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/svc"

	"github.com/google/uuid"
)

type OpenSessionLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewOpenSessionLogic(ctx context.Context, svcCtx *svc.ServiceContext) *OpenSessionLogic {
	return &OpenSessionLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *OpenSessionLogic) OpenSession(in *pb.OpenSessionRequest) (*pb.Session, error) {
	if err := sessionHash(in.AccessKeyHash); err != nil {
		return nil, err
	}
	var (
		session *model.Session
		err     error
	)
	if in.DeviceId == "" {
		name, nameErr := initialName(in.DeviceName)
		if nameErr != nil {
			return nil, nameErr
		}
		session, err = l.svcCtx.Devices.CreateSession(l.ctx, uuid.NewString(), name, in.AccessKeyHash, in.LocalAgent)
	} else {
		id, idErr := deviceID(in.DeviceId)
		if idErr != nil {
			return nil, idErr
		}
		session, err = l.svcCtx.Devices.ReopenSession(l.ctx, id, in.AccessKeyHash, in.LocalAgent)
	}
	if err != nil {
		return nil, storageError(err)
	}
	return sessionView(session), nil
}
