package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/agentmanagepb"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/internal/svc"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type SetAgentEnabledLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewSetAgentEnabledLogic(ctx context.Context, svcCtx *svc.ServiceContext) *SetAgentEnabledLogic {
	return &SetAgentEnabledLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *SetAgentEnabledLogic) SetAgentEnabled(in *agentmanagepb.EnabledRequest) (*agentmanagepb.Empty, error) {
	id, err := deviceID(in.DeviceId)
	if err != nil {
		return nil, err
	}
	if in.Enabled == nil {
		return nil, status.Error(codes.InvalidArgument, "缺少 enabled")
	}
	return changed(l.svcCtx.Instances.Enable(l.ctx, id, *in.Enabled))
}
