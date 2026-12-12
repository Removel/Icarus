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
	"golang.org/x/crypto/bcrypt"
)

// 直连 RPC 不经过 HTTP 校验。使用 validator 自带的字段映射，不修改生成的 Protobuf 类型。
var loginValidator = common.NewValidator()

func init() {
	loginValidator.RegisterStructValidationMapRules(map[string]string{
		"Username": "required,notblank,max=64",
		"Password": "required",
		"DeviceId": "required,uuid4_rfc4122",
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

	user, err := l.svcCtx.IdentityModel.FindUserByUsername(l.ctx, strings.TrimSpace(in.Username))
	if err != nil {
		return loginStorageError(err), nil
	}
	if user == nil || user.PasswordHash == nil || len(in.Password) > 72 ||
		bcrypt.CompareHashAndPassword([]byte(*user.PasswordHash), []byte(in.Password)) != nil {
		return &accesspb.LoginResponse{Code: 100006, Message: "账号或密码错误"}, nil
	}
	if !user.Enabled {
		return &accesspb.LoginResponse{Code: 100007, Message: "当前账号已被禁用"}, nil
	}

	key := newAccessKey()
	if err := l.svcCtx.LoginModel.SetLogin(l.ctx, in.DeviceId, key); err != nil {
		return loginStorageError(err), nil
	}
	return &accesspb.LoginResponse{Message: "success", Data: &accesspb.LoginResult{AccessKey: key}}, nil
}

func loginStorageError(err error) *accesspb.LoginResponse {
	code, message := storageFailure(err)
	return &accesspb.LoginResponse{Code: code, Message: message}
}

func storageFailure(err error) (int32, string) {
	if errors.Is(err, context.DeadlineExceeded) {
		return 900003, "操作超时"
	}
	return 900004, "数据存储服务异常"
}
