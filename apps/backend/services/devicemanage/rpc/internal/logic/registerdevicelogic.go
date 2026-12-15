package logic

import (
	"context"

	pb "github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanagepb"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/svc"

	"github.com/google/uuid"
)

type RegisterDeviceLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewRegisterDeviceLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RegisterDeviceLogic {
	return &RegisterDeviceLogic{ctx: ctx, svcCtx: svcCtx}
}

// RegisterDevice 仅供 Access 在用户通过账号校验后调用，登记不代表服务配对。
func (l *RegisterDeviceLogic) RegisterDevice(in *pb.RegisterDeviceRequest) (*pb.RegisterDeviceResponse, error) {
	id := in.DeviceId
	var err error
	if id == "" {
		name, nameErr := initialName(in.DeviceName)
		if nameErr != nil {
			return nil, nameErr
		}
		id = uuid.NewString()
		err = l.svcCtx.Devices.CreateDevice(l.ctx, id, name, false)
	} else {
		id, err = deviceID(id)
		if err != nil {
			return nil, err
		}
		err = l.svcCtx.Devices.RecordLogin(l.ctx, id)
	}
	if err != nil {
		return nil, storageError(err)
	}
	return &pb.RegisterDeviceResponse{DeviceId: id}, nil
}
