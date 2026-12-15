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
	for _, tc := range []struct {
		method, key string
		want        codes.Code
	}{
		{devicemanagepb.DeviceManage_ListDevices_FullMethodName, "", codes.Unauthenticated},
		{devicemanagepb.DeviceManage_ListDevices_FullMethodName, "access", codes.PermissionDenied},
		{devicemanagepb.DeviceManage_ListDevices_FullMethodName, "manager", codes.OK},
		{devicemanagepb.DeviceManage_UpdatePermissions_FullMethodName, "manager", codes.OK},
		{devicemanagepb.DeviceManage_OpenSession_FullMethodName, "", codes.Unauthenticated},
		{devicemanagepb.DeviceManage_OpenSession_FullMethodName, "manager", codes.PermissionDenied},
		{devicemanagepb.DeviceManage_OpenSession_FullMethodName, "access", codes.OK},
		{devicemanagepb.DeviceManage_CheckSession_FullMethodName, "access", codes.OK},
		{devicemanagepb.DeviceManage_CloseSession_FullMethodName, "access", codes.OK},
		{devicemanagepb.DeviceManage_RevokeSession_FullMethodName, "access", codes.OK},
		{devicemanagepb.DeviceManage_ListSessions_FullMethodName, "access", codes.OK},
	} {
		ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("identity-type", "user", "x-service-key", tc.key))
		called := false
		_, err := check(ctx, nil, &grpc.UnaryServerInfo{FullMethod: tc.method}, func(context.Context, any) (any, error) {
			called = true
			return nil, nil
		})
		if status.Code(err) != tc.want || called != (tc.want == codes.OK) {
			t.Fatalf("%s 期望 %v 实际 %v", tc.method, tc.want, err)
		}
	}
}
