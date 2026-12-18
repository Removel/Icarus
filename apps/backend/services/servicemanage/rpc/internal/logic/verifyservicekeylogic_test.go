package logic_test

import (
	"testing"

	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/testutil"
	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestVerifyServiceKey(t *testing.T) {
	s, _, _ := testutil.ManagementFixture(t)
	ctx := t.Context()
	created, err := s.CreateService(ctx, &pb.CreateServiceRequest{ServiceName: "client", AllowUserControl: true, AllowAgentControl: true, Url: "https://example.test"})
	if err != nil {
		t.Fatal(err)
	}
	id, keys := created.Service.ServiceId, created.Keys
	verify := func(want codes.Code, auth ...string) *pb.ServiceIdentity {
		t.Helper()
		md := metadata.Pairs("service_id", "伪造的服务 ID")
		md.Set("authorization", auth...)
		identity, err := s.VerifyServiceKey(metadata.NewIncomingContext(ctx, md), &pb.Empty{})
		if status.Code(err) != want || (identity != nil) != (want == codes.OK) {
			t.Fatalf("期望 %s，实际 %v", want, err)
		}
		return identity
	}
	for key, kind := range map[string]pb.KeyType{keys.ServiceKey: pb.KeyType_KEY_TYPE_SERVICE, keys.UserKey: pb.KeyType_KEY_TYPE_USER} {
		identity := verify(codes.OK, "Bearer "+key)
		if identity.ServiceId != id || identity.ServiceName != "client" || identity.KeyType != kind || !identity.Enabled || !identity.AllowAgentControl || !identity.AllowUserControl {
			t.Fatal("服务身份和权限应来自已注册服务")
		}
	}
	verify(codes.Unauthenticated)
	verify(codes.Unauthenticated, "Basic "+keys.UserKey)
	verify(codes.Unauthenticated, "Bearer "+keys.ServiceKey, "Bearer "+keys.UserKey)
	verify(codes.Unauthenticated, "Bearer "+keys.AgentKey)
	verify(codes.Unauthenticated, "Bearer uk_invalid")
	if _, err := s.UpdateService(ctx, &pb.UpdateServiceRequest{ServiceId: id, AllowUserControl: new(false)}); err != nil {
		t.Fatal(err)
	}
	verify(codes.PermissionDenied, "Bearer "+keys.UserKey)
	if verify(codes.OK, "Bearer "+keys.ServiceKey).AllowUserControl {
		t.Fatal("服务身份应反映最新权限")
	}
	if _, err := s.UpdateService(ctx, &pb.UpdateServiceRequest{ServiceId: id, Enabled: new(false)}); err != nil {
		t.Fatal(err)
	}
	verify(codes.PermissionDenied, "Bearer "+keys.ServiceKey)
}
