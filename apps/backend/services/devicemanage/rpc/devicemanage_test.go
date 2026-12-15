package main

import (
	"context"
	"testing"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanagepb"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestInternalCaller(t *testing.T) {
	keys := common.ServiceKeys{Manager: "manager", Access: "access"}
	check := internalAuth(keys)
	const method = devicemanagepb.DeviceManage_Pair_FullMethodName
	const remove = devicemanagepb.DeviceManage_DeleteDevice_FullMethodName
	const register = devicemanagepb.DeviceManage_RegisterDevice_FullMethodName
	for _, tc := range []struct {
		method, key string
		want        codes.Code
	}{
		{remove, "", codes.Unauthenticated}, {remove, "access", codes.OK}, {remove, "manager", codes.PermissionDenied},
		{register, "", codes.Unauthenticated}, {register, "access", codes.OK}, {register, "manager", codes.PermissionDenied},
		{method, "", codes.Unauthenticated}, {method, "invalid", codes.Unauthenticated}, {method, "access", codes.PermissionDenied}, {method, "manager", codes.OK},
	} {
		ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("identity-type", "user", "x-service-key", tc.key))
		called := false
		_, err := check(ctx, nil, &grpc.UnaryServerInfo{FullMethod: tc.method}, func(context.Context, any) (any, error) { called = true; return nil, nil })
		if status.Code(err) != tc.want || called != (tc.want == codes.OK) {
			t.Fatalf("%s 期望 %v 实际 %v", tc.method, tc.want, err)
		}
	}
}
