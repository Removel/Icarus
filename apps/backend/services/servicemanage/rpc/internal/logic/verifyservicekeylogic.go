package logic

import (
	"context"
	"errors"
	"strings"

	"github.com/Removel/Icarus/apps/backend/common/serviceauth"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/credential"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/svc"
	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"
)

type VerifyServiceKeyLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewVerifyServiceKeyLogic(ctx context.Context, svcCtx *svc.ServiceContext) *VerifyServiceKeyLogic {
	return &VerifyServiceKeyLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *VerifyServiceKeyLogic) VerifyServiceKey(_ *pb.Empty) (*pb.ServiceIdentity, error) {
	key, err := serviceauth.Bearer(l.ctx)
	if err != nil {
		return nil, err
	}
	return VerifyKey(l.ctx, l.svcCtx.Services, key)
}

// ServiceAuth 已校验 service_key；工具调用方只能是系统注册的 agent 服务。
func requireAgent(ctx context.Context) error {
	if serviceauth.FromContext(ctx).GetServiceName() != "agent" {
		return status.Error(codes.PermissionDenied, "仅 Agent 服务可访问工具")
	}
	return nil
}

// VerifyKey 供本地拦截器和对外 RPC 共用。身份校验不依赖心跳，离线服务也能重新上报。
func VerifyKey(ctx context.Context, services *model.Store, key string) (*pb.ServiceIdentity, error) {
	invalid := status.Error(codes.Unauthenticated, "服务凭据无效")
	var row *model.Service
	var kind pb.KeyType
	var err error
	switch {
	case strings.HasPrefix(key, credential.ServicePrefix):
		kind = pb.KeyType_KEY_TYPE_SERVICE
		row, err = services.ByServiceKeyHash(ctx, credential.Hash(key))
	case strings.HasPrefix(key, credential.UserPrefix):
		kind = pb.KeyType_KEY_TYPE_USER
		row, err = services.ByUserKeyHash(ctx, credential.Hash(key))
	default:
		return nil, invalid
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, invalid
	}
	if err != nil {
		return nil, serviceError(err)
	}
	if !row.Enabled || (kind == pb.KeyType_KEY_TYPE_USER && !row.AllowUserControl) {
		return nil, status.Error(codes.PermissionDenied, "服务已禁用或用户控制权限已关闭")
	}
	return &pb.ServiceIdentity{
		ServiceId: row.ServiceID, ServiceName: row.ServiceName, KeyType: kind, Enabled: row.Enabled,
		AllowAgentControl: row.AllowAgentControl, AllowUserControl: row.AllowUserControl,
	}, nil
}
