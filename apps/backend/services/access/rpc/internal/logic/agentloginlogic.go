package logic

import (
	"context"
	"strings"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/accesspb"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/agentmanage"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type AgentLoginLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAgentLoginLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AgentLoginLogic {
	return &AgentLoginLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *AgentLoginLogic) AgentLogin(in *accesspb.AgentLoginRequest) (*accesspb.LoginResponse, error) {
	if in.DeviceId == "" || strings.TrimSpace(in.AgentKey) == "" {
		return &accesspb.LoginResponse{Code: 100002, Message: "缺少必要参数"}, nil
	}
	if loginValidator.Var(in.DeviceId, "uuid4_rfc4122") != nil {
		return &accesspb.LoginResponse{Code: 100001, Message: "参数错误"}, nil
	}
	id := strings.ToLower(in.DeviceId)
	ticket, err := l.svcCtx.LoginModel.BeginAgentLogin(l.ctx, id)
	if err != nil {
		return loginStorageError(err), nil
	}
	ctx := common.ServiceContext(l.ctx, l.svcCtx.VerifyKey)
	_, err = l.svcCtx.Manager.VerifyAgent(ctx, &agentmanage.VerifyRequest{
		DeviceId: id,
		AgentKey: in.AgentKey,
	})
	if err != nil {
		if common.IsServiceAuthError(err) {
			return &accesspb.LoginResponse{Code: 900002, Message: "认证服务暂不可用"}, nil
		}
		switch status.Code(err) {
		case codes.Unauthenticated:
			return &accesspb.LoginResponse{Code: 100006, Message: "实例凭据无效"}, nil
		case codes.PermissionDenied:
			return &accesspb.LoginResponse{Code: 100007, Message: "实例已禁用"}, nil
		case codes.DeadlineExceeded:
			return &accesspb.LoginResponse{Code: 900003, Message: "验证超时"}, nil
		case codes.Internal:
			return &accesspb.LoginResponse{Code: 900004, Message: "存储服务异常"}, nil
		default:
			return &accesspb.LoginResponse{Code: 900002, Message: "认证服务暂不可用"}, nil
		}
	}
	key := newAccessKey()
	ok, err := l.svcCtx.LoginModel.FinishAgentLogin(l.ctx, id, ticket, key)
	if err != nil {
		return loginStorageError(err), nil
	}
	if !ok {
		return &accesspb.LoginResponse{Code: 100006, Message: "登录请求已失效"}, nil
	}
	return &accesspb.LoginResponse{Message: "success", Data: &accesspb.LoginResult{AccessKey: key}}, nil
}
