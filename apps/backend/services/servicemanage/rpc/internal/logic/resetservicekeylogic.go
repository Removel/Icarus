package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"github.com/zeromicro/go-zero/core/logx"
)

type ResetServiceKeyLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewResetServiceKeyLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ResetServiceKeyLogic {
	return &ResetServiceKeyLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

func (l *ResetServiceKeyLogic) ResetServiceKey(in *servicemanagepb.ResetServiceKeyRequest) (*servicemanagepb.ResetServiceKeyResponse, error) {
	id, err := serviceID(in.GetServiceId())
	if err != nil {
		return nil, err
	}
	var key string
	_, err = l.svcCtx.Services.Update(l.ctx, id, func(row *model.Service) error {
		var err error
		key, err = issueKey(row, in.KeyType, l.svcCtx.KeyCipher)
		return err
	})
	if err != nil {
		return nil, serviceError(err)
	}
	return &servicemanagepb.ResetServiceKeyResponse{Key: key}, nil
}
