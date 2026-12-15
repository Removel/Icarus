package logic

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/accesspb"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanage"

	"github.com/zeromicro/go-zero/core/logx"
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
	ctx := common.ServiceContext(l.ctx, l.svcCtx.AccessRPCKey)
	device, err := l.svcCtx.Manager.RegisterDevice(ctx, &devicemanage.RegisterDeviceRequest{
		DeviceId: id, DeviceName: strings.TrimSpace(in.DeviceName),
	})
	if err != nil {
		return registrationError(err), nil
	}
	if loginValidator.Var(device.GetDeviceId(), "uuid4_rfc4122") != nil || (id != "" && id != device.DeviceId) {
		return &accesspb.LoginResponse{Code: 900001, Message: "设备登记结果无效"}, nil
	}

	key := newAccessKey()
	if err := l.svcCtx.LoginModel.SetLogin(l.ctx, device.DeviceId, key); err != nil {
		if id == "" {
			// 首次登记才有新记录。原请求超时后，仍给补偿调用一个独立的短超时。
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer cancel()
			if _, cleanupErr := l.svcCtx.Manager.DeleteDevice(cleanup, &devicemanage.DeviceRequest{DeviceId: device.DeviceId}); cleanupErr != nil {
				logx.WithContext(l.ctx).Errorf("首次登录失败，设备登记清理未完成：device_id=%s，状态=%s", device.DeviceId, status.Code(cleanupErr))
			}
		}
		return loginStorageError(err), nil
	}
	return &accesspb.LoginResponse{Message: "success", Data: &accesspb.LoginResult{DeviceId: device.DeviceId, AccessKey: key}}, nil
}

func registrationError(err error) *accesspb.LoginResponse {
	switch status.Code(err) {
	case codes.NotFound:
		return &accesspb.LoginResponse{Code: 300001, Message: "设备不存在"}
	case codes.InvalidArgument:
		return &accesspb.LoginResponse{Code: 100001, Message: "设备参数错误"}
	case codes.DeadlineExceeded:
		return &accesspb.LoginResponse{Code: 900003, Message: "设备登记超时"}
	case codes.Internal:
		return &accesspb.LoginResponse{Code: 900004, Message: "数据存储服务异常"}
	default:
		return &accesspb.LoginResponse{Code: 900002, Message: "设备登记服务暂不可用"}
	}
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
