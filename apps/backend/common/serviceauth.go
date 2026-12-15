package common

import (
	"context"
	"crypto/subtle"
	"errors"
	"os"
	"strings"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// 两种内部调用方凭据与登录态、上游服务密钥相互独立。
type ServiceKeys struct {
	Manager string
	Access  string
}

func ManagerKey() string { return os.Getenv("ICARUS_BACKEND_MANAGER_KEY") }

func LoadAccessRPCKey() (string, error) {
	key := os.Getenv("ICARUS_BACKEND_ACCESS_RPC_KEY")
	if strings.TrimSpace(key) == "" {
		return "", errors.New("请设置 ICARUS_BACKEND_ACCESS_RPC_KEY")
	}
	return key, nil
}

func LoadServiceKeys() (ServiceKeys, error) {
	access, err := LoadAccessRPCKey()
	if err != nil {
		return ServiceKeys{}, err
	}
	keys := ServiceKeys{Manager: ManagerKey(), Access: access}
	if strings.TrimSpace(keys.Manager) == "" || keys.Manager == keys.Access {
		return ServiceKeys{}, errors.New("请设置不同且非空的 ICARUS_BACKEND_MANAGER_KEY 和 ICARUS_BACKEND_ACCESS_RPC_KEY")
	}
	return keys, nil
}

func ServiceContext(ctx context.Context, key string) context.Context {
	return metadata.NewOutgoingContext(ctx, metadata.Pairs("x-service-key", key))
}

func (k ServiceKeys) Check(ctx context.Context, expected string) error {
	values := metadata.ValueFromIncomingContext(ctx, "x-service-key")
	denied := serviceError(codes.Unauthenticated, "服务凭据无效")
	if len(values) != 1 || values[0] == "" {
		return denied
	}
	match := func(key string) bool { return subtle.ConstantTimeCompare([]byte(values[0]), []byte(key)) == 1 }
	if match(expected) {
		return nil
	}
	if match(k.Access) || match(k.Manager) {
		return serviceError(codes.PermissionDenied, "服务无权调用此方法")
	}
	return denied
}

// 服务凭据错误与用户凭据错误可能共用 gRPC 状态码，调用方按结构化详情区分。
func serviceError(code codes.Code, message string) error {
	s, err := status.New(code, message).WithDetails(&errdetails.ErrorInfo{Domain: "icarus.backend", Reason: "SERVICE_AUTH"})
	if err != nil {
		return status.Error(codes.Unavailable, "服务认证不可用")
	}
	return s.Err()
}

func IsServiceAuthError(err error) bool {
	if err == nil {
		return false
	}
	for _, detail := range status.Convert(err).Details() {
		if info, ok := detail.(*errdetails.ErrorInfo); ok && info.Domain == "icarus.backend" && info.Reason == "SERVICE_AUTH" {
			return true
		}
	}
	return false
}
