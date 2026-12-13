package main

import (
	"context"
	"testing"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/agentmanagepb"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestInternalCaller(t *testing.T) {
	keys := common.ServiceKeys{Manager: "manager", Access: "access"}
	check := internalAuth(keys)
	const method = agentmanagepb.AgentManage_Pair_FullMethodName
	for _, tc := range []struct {
		method, key string
		want        codes.Code
	}{
		{method, "", codes.Unauthenticated}, {method, "invalid", codes.Unauthenticated}, {method, "access", codes.PermissionDenied}, {method, "manager", codes.OK}, {agentmanagepb.AgentManage_VerifyAgent_FullMethodName, "access", codes.OK}, {agentmanagepb.AgentManage_VerifyAgent_FullMethodName, "manager", codes.PermissionDenied},
	} {
		ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("identity-type", "user", "x-service-key", tc.key))
		called := false
		_, err := check(ctx, nil, &grpc.UnaryServerInfo{FullMethod: tc.method}, func(context.Context, any) (any, error) { called = true; return nil, nil })
		if status.Code(err) != tc.want || called != (tc.want == codes.OK) {
			t.Fatalf("%s 期望 %v 实际 %v", tc.method, tc.want, err)
		}
	}
}
