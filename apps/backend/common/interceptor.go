package common

import (
	"context"
	"errors"
	"slices"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// IsHealthMethod 只匹配标准 gRPC 一元健康检查，不豁免业务方法。
func IsHealthMethod(method string) bool {
	return method == grpc_health_v1.Health_Check_FullMethodName || method == grpc_health_v1.Health_List_FullMethodName
}

// RequireLogin 默认保护所有业务方法。只有校验通过后才向业务层提供登录设备信息。
func RequireLogin(check func(context.Context, string, string) (bool, error), public ...string) grpc.UnaryServerInterceptor {
	validate := NewValidator()
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		if IsHealthMethod(info.FullMethod) || slices.Contains(public, info.FullMethod) {
			return next(ctx, req)
		}
		denied := status.Error(codes.Unauthenticated, "未认证或凭据无效")
		auth := metadata.ValueFromIncomingContext(ctx, "authorization")
		devices := metadata.ValueFromIncomingContext(ctx, "x-device-id")
		if len(auth) != 1 || len(devices) != 1 || validate.Var(devices[0], "uuid4_rfc4122") != nil {
			return nil, denied
		}
		scheme, key, ok := strings.Cut(auth[0], " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || key == "" {
			return nil, denied
		}
		deviceID := strings.ToLower(devices[0])
		valid, err := check(ctx, deviceID, key)
		if errors.Is(err, ErrLoginExpired) {
			return nil, status.Error(codes.Unauthenticated, ErrLoginExpired.Error())
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, status.Error(codes.DeadlineExceeded, "操作超时")
		}
		if err != nil {
			return nil, status.Error(codes.Unavailable, "认证服务暂不可用")
		}
		if !valid {
			return nil, denied
		}
		identity := LoginIdentity{DeviceID: deviceID, accessKey: key}
		return next(context.WithValue(ctx, loginIdentityKey{}, identity), req)
	}
}
