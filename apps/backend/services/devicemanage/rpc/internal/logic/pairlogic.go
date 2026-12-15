package logic

import (
	"context"
	"errors"

	pb "github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanagepb"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/svc"

	"github.com/google/uuid"
)

type PairLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPairLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PairLogic {
	return &PairLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *PairLogic) Pair(in *pb.PairRequest) (*pb.PairResult, error) {
	consume := func() error {
		return l.svcCtx.Pairs.ConsumePairCode(l.ctx, in.PairCode)
	}

	var id string
	var err error
	if in.DeviceId == "" {
		name, nameErr := initialName(in.DeviceName)
		if nameErr != nil {
			return nil, nameErr
		}
		if err = consume(); err == nil {
			id = uuid.NewString()
			err = l.svcCtx.Devices.CreateDevice(l.ctx, id, name, true)
		}
	} else {
		id, err = deviceID(in.DeviceId)
		if err != nil {
			return nil, err
		}
		if err := l.checkCode(in.PairCode); err != nil {
			return nil, storageError(err)
		}
		err = l.svcCtx.Devices.PairExisting(l.ctx, id, consume)
		// 等待行锁期间，同一码可能已被先完成的请求消费。
		if errors.Is(err, model.ErrAlreadyPaired) {
			if checkErr := l.checkCode(in.PairCode); checkErr != nil {
				return nil, storageError(checkErr)
			}
		}
	}
	if err != nil {
		return nil, storageError(err)
	}
	return &pb.PairResult{DeviceId: id}, nil
}

func (l *PairLogic) checkCode(code string) error {
	valid, err := l.svcCtx.Pairs.ValidPairCode(l.ctx, code)
	if err != nil {
		return err
	}
	if !valid {
		return model.ErrInvalidPairCode
	}
	return nil
}
