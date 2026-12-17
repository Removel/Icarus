package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"github.com/zeromicro/go-zero/core/logx"
)

type UpdateServiceLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewUpdateServiceLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UpdateServiceLogic {
	return &UpdateServiceLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

func (l *UpdateServiceLogic) UpdateService(in *servicemanagepb.UpdateServiceRequest) (*servicemanagepb.UpdateServiceResponse, error) {
	id, err := serviceID(in.GetServiceId())
	if err != nil {
		return nil, err
	}
	var keys *servicemanagepb.ServiceKeys
	var online bool
	updated, err := l.svcCtx.Services.Update(l.ctx, id, func(row *model.Service) error {
		if in.ServiceName != nil {
			row.ServiceName = *in.ServiceName
		}
		if in.Url != nil {
			row.URL = serviceURL(*in.Url)
		}
		if in.AllowAgentControl != nil {
			row.AllowAgentControl = *in.AllowAgentControl
		}
		if in.AllowUserControl != nil {
			row.AllowUserControl = *in.AllowUserControl
		}
		if in.Enabled != nil {
			row.Enabled = *in.Enabled
		}
		if err := validateService(row); err != nil {
			return err
		}
		var err error
		keys, err = issueMissingKeys(row, l.svcCtx.KeyCipher)
		if err != nil {
			return err
		}
		// 在提交前读取状态，避免 Redis 故障导致已签发的明文 Key 无法返回。
		if !row.Enabled {
			return l.svcCtx.Statuses.Offline(l.ctx, id)
		}
		state, err := l.svcCtx.Statuses.Get(l.ctx, id)
		online = state != nil
		return err
	})
	if err != nil {
		return nil, serviceError(err)
	}
	return &servicemanagepb.UpdateServiceResponse{Service: serviceView(updated, online), Keys: keys}, nil
}
