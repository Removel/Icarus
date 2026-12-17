package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/logx"
)

type CreateServiceLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewCreateServiceLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CreateServiceLogic {
	return &CreateServiceLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

// 服务管理。只有创建、首次开通权限和重置时返回新生成的明文 Key。
func (l *CreateServiceLogic) CreateService(in *servicemanagepb.CreateServiceRequest) (*servicemanagepb.CreateServiceResponse, error) {
	row := &model.Service{
		ServiceID: uuid.NewString(), ServiceName: in.GetServiceName(), URL: serviceURL(in.GetUrl()),
		AllowAgentControl: in.GetAllowAgentControl(), AllowUserControl: in.GetAllowUserControl(), Enabled: true,
	}
	if err := validateService(row); err != nil {
		return nil, err
	}
	keys, err := issueMissingKeys(row, l.svcCtx.KeyCipher)
	if err != nil {
		return nil, err
	}
	if err := l.svcCtx.Services.Create(l.ctx, row); err != nil {
		return nil, serviceError(err)
	}
	return &servicemanagepb.CreateServiceResponse{Service: serviceView(row, false), Keys: keys}, nil
}
