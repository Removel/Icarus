// Package serviceauth 提取接入服务凭据，并按 RPC 方法限制可用身份。
package serviceauth

import (
	"context"
	"strings"

	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type identityKey struct{}

func FromContext(ctx context.Context) *pb.ServiceIdentity {
	identity, _ := ctx.Value(identityKey{}).(*pb.ServiceIdentity)
	return identity
}

func Bearer(ctx context.Context) (string, error) {
	values := metadata.ValueFromIncomingContext(ctx, "authorization")
	if len(values) == 1 {
		scheme, key, ok := strings.Cut(values[0], " ")
		if ok && strings.EqualFold(scheme, "Bearer") && key != "" && !strings.ContainsAny(key, " \t\r\n") {
			return key, nil
		}
	}
	return "", status.Error(codes.Unauthenticated, "缺少或无效的服务凭据")
}

// Unary 仅处理声明了凭据类型的方法。校验器负责验证凭据、服务启用状态及用户控制权限。
func Unary(verify func(context.Context, string) (*pb.ServiceIdentity, error), methods map[string]pb.KeyType) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		kind, required := methods[info.FullMethod]
		if !required {
			return next(ctx, req)
		}
		key, err := Bearer(ctx)
		if err != nil {
			return nil, err
		}
		identity, err := verify(ctx, key)
		if err != nil {
			return nil, err
		}
		if identity.GetKeyType() != kind {
			return nil, status.Error(codes.PermissionDenied, "凭据类型无权访问此接口")
		}
		return next(context.WithValue(ctx, identityKey{}, identity), req)
	}
}
