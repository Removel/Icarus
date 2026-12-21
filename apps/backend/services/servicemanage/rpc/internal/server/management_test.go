package server_test

import (
	"context"
	"testing"

	"github.com/Removel/Icarus/apps/backend/common/serviceauth"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/server"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/testutil"
	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestManagementAuthorization(t *testing.T) {
	s, c, _ := testutil.ManagementFixture(t)
	register := func(name string) *pb.CreateServiceResponse {
		t.Helper()
		out, err := s.CreateService(t.Context(), &pb.CreateServiceRequest{ServiceName: name, AllowUserControl: true})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	web, other := register("webui"), register("other")
	id := web.Service.ServiceId
	auth := server.ServiceAuth(c.Services)
	check := func(method, key, wantID string, want codes.Code) {
		t.Helper()
		ctx := t.Context()
		if key != "" {
			ctx = metadata.NewIncomingContext(ctx, metadata.Pairs("authorization", "Bearer "+key))
		}
		called := false
		_, err := auth(ctx, nil, &grpc.UnaryServerInfo{FullMethod: method}, func(ctx context.Context, _ any) (any, error) {
			called = true
			if identity := serviceauth.FromContext(ctx); identity.GetServiceId() != wantID {
				t.Fatal("上下文应包含当前凭据对应的身份")
			}
			return nil, nil
		})
		if status.Code(err) != want || called != (want == codes.OK) {
			t.Fatalf("%s 鉴权结果应为 %v，实际 %v", method, want, err)
		}
	}
	for _, method := range []string{pb.ServiceManage_CreateService_FullMethodName, pb.ServiceManage_GetService_FullMethodName,
		pb.ServiceManage_ListServices_FullMethodName, pb.ServiceManage_UpdateService_FullMethodName,
		pb.ServiceManage_DeleteService_FullMethodName, pb.ServiceManage_ResetServiceKey_FullMethodName} {
		check(method, "", "", codes.Unauthenticated)
		check(method, web.Keys.ServiceKey, "", codes.PermissionDenied)
		check(method, other.Keys.UserKey, other.Service.ServiceId, codes.OK)
		check(method, web.Keys.UserKey, id, codes.OK)
	}
	for _, method := range []string{pb.ServiceManage_ReportStatus_FullMethodName, pb.ServiceManage_Offline_FullMethodName} {
		check(method, web.Keys.ServiceKey, id, codes.OK)
		check(method, web.Keys.UserKey, "", codes.PermissionDenied)
	}
	method := pb.ServiceManage_ListServices_FullMethodName
	reset, err := s.ResetServiceKey(t.Context(), &pb.ResetServiceKeyRequest{ServiceId: id, KeyType: pb.KeyType_KEY_TYPE_USER})
	if err != nil {
		t.Fatal(err)
	}
	check(method, web.Keys.UserKey, "", codes.Unauthenticated)
	check(method, reset.Key, id, codes.OK)
	if _, err := s.UpdateService(t.Context(), &pb.UpdateServiceRequest{ServiceId: id, AllowUserControl: new(false)}); err != nil {
		t.Fatal(err)
	}
	check(method, reset.Key, "", codes.PermissionDenied)
	if _, err := s.UpdateService(t.Context(), &pb.UpdateServiceRequest{ServiceId: other.Service.ServiceId, Enabled: new(false)}); err != nil {
		t.Fatal(err)
	}
	check(method, other.Keys.UserKey, "", codes.PermissionDenied)
	check("/grpc.health.v1.Health/Check", "", "", codes.OK)
}
