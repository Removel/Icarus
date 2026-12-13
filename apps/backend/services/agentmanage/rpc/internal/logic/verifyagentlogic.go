package logic

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"

	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/agentmanagepb"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/internal/svc"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type VerifyAgentLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewVerifyAgentLogic(ctx context.Context, svcCtx *svc.ServiceContext) *VerifyAgentLogic {
	return &VerifyAgentLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *VerifyAgentLogic) VerifyAgent(in *agentmanagepb.VerifyRequest) (*agentmanagepb.Empty, error) {
	id, err := deviceID(in.DeviceId)
	if err != nil {
		return nil, err
	}
	record, err := l.svcCtx.Instances.Get(l.ctx, id)
	if err != nil && !errors.Is(err, model.ErrInstanceNotFound) {
		return nil, storageError(err)
	}
	sum := sha256.Sum256([]byte(in.AgentKey))
	if record == nil || subtle.ConstantTimeCompare(record.AgentKeyHash, sum[:]) != 1 {
		return nil, status.Error(codes.Unauthenticated, "实例凭据无效")
	}
	if !record.Enabled {
		return nil, status.Error(codes.PermissionDenied, "实例已禁用")
	}
	return &agentmanagepb.Empty{}, nil
}
