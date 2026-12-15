package logic

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/accesspb"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/svc"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// 直连 RPC 不经过 HTTP 校验。使用 validator 自带的字段映射，不修改生成的 Protobuf 类型。
var loginValidator = common.NewValidator()

func init() {
	loginValidator.RegisterStructValidationMapRules(map[string]string{
		"Username":   "required,notblank,max=64",
		"Password":   "required",
		"DeviceId":   "omitempty,uuid4_rfc4122",
		"DeviceName": "omitempty,notblank,max=128",
		"LocalAgent": "required",
	}, accesspb.LoginRequest{})
}

func newAccessKey() string {
	var secret [32]byte
	rand.Read(secret[:])
	return base64.RawURLEncoding.EncodeToString(secret[:])
}

type LoginLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewLoginLogic(ctx context.Context, svcCtx *svc.ServiceContext) *LoginLogic {
	return &LoginLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *LoginLogic) Login(in *accesspb.LoginRequest) (*accesspb.LoginResponse, error) {
	if err := loginValidator.Struct(in); err != nil {
		code, message := common.ValidationFailure(err)
		return &accesspb.LoginResponse{Code: code, Message: message}, nil
	}
	if !l.svcCtx.User.CheckPassword(in.Username, in.Password) {
		return &accesspb.LoginResponse{Code: 100006, Message: "账号或密码错误"}, nil
	}

	id := strings.ToLower(in.DeviceId)
	key := newAccessKey()
	session, err := l.svcCtx.Sessions.OpenSession(l.ctx, id, strings.TrimSpace(in.DeviceName), in.GetLocalAgent(), key)
	if err != nil {
		return sessionError(err), nil
	}
	if loginValidator.Var(session.GetDeviceId(), "uuid4_rfc4122") != nil || (id != "" && id != session.GetDeviceId()) {
		return &accesspb.LoginResponse{Code: 900001, Message: "设备登录结果无效"}, nil
	}
	return &accesspb.LoginResponse{Message: "success", Data: &accesspb.LoginResult{
		DeviceId: session.DeviceId, AccessKey: key,
		AllowControl: session.AllowControl, LocalAgent: session.LocalAgent,
	}}, nil
}

func sessionError(err error) *accesspb.LoginResponse {
	switch status.Code(err) {
	case codes.NotFound:
		return &accesspb.LoginResponse{Code: 300001, Message: "设备不存在"}
	case codes.InvalidArgument:
		return &accesspb.LoginResponse{Code: 100001, Message: "设备参数错误"}
	case codes.DeadlineExceeded:
		return &accesspb.LoginResponse{Code: 900003, Message: "设备登录超时"}
	case codes.Internal:
		return &accesspb.LoginResponse{Code: 900004, Message: "数据存储服务异常"}
	default:
		return &accesspb.LoginResponse{Code: 900002, Message: "设备登录服务暂不可用"}
	}
}

func storageFailure(err error) (int32, string) {
	if errors.Is(err, context.DeadlineExceeded) || status.Code(err) == codes.DeadlineExceeded {
		return 900003, "操作超时"
	}
	if status.Code(err) == codes.Internal {
		return 900004, "数据存储服务异常"
	}
	return 900002, "设备登录服务暂不可用"
}
