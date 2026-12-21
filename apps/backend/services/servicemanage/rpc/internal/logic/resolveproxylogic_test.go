package logic_test

import (
	"context"
	"testing"
	"time"

	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestResolveProxy(t *testing.T) {
	client, source, r := statusFixture(t)
	ctx := t.Context()
	withKey := func(key string) context.Context {
		return metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+key)
	}
	user := withKey(source.Keys.UserKey)
	target, err := client.CreateService(user, &pb.CreateServiceRequest{ServiceName: "agent", AllowUserControl: true, Url: "https://example.test/base"})
	if err != nil {
		t.Fatal(err)
	}
	check := func(caller context.Context, name string, want codes.Code) *pb.ResolveProxyResponse {
		t.Helper()
		out, err := client.ResolveProxy(caller, &pb.ResolveProxyRequest{ServiceName: name})
		if status.Code(err) != want {
			t.Fatalf("%s 期望 %v，实际 %v", name, want, err)
		}
		return out
	}
	check(ctx, "agent", codes.Unauthenticated)
	check(withKey(source.Keys.ServiceKey), "agent", codes.PermissionDenied)
	check(user, "missing", codes.NotFound)
	check(user, "sensor", codes.FailedPrecondition)
	check(user, "agent", codes.FailedPrecondition)
	if _, err := client.ReportStatus(withKey(target.Keys.ServiceKey), &pb.ReportStatusRequest{}); err != nil {
		t.Fatal(err)
	}
	out := check(user, "agent", codes.OK)
	if out.Url != target.Service.Url || out.UserKey != target.Keys.UserKey {
		t.Fatal("无 Tool 声明时也应返回目标地址及用户凭据")
	}
	id := target.Service.ServiceId
	reset, err := client.ResetServiceKey(user, &pb.ResetServiceKeyRequest{ServiceId: id, KeyType: pb.KeyType_KEY_TYPE_USER})
	if err != nil {
		t.Fatal(err)
	}
	if check(user, "agent", codes.OK).UserKey != reset.Key {
		t.Fatal("未使用重置后的目标凭据")
	}
	if _, err := client.UpdateService(user, &pb.UpdateServiceRequest{ServiceId: id, AllowUserControl: new(false)}); err != nil {
		t.Fatal(err)
	}
	check(user, "agent", codes.PermissionDenied)
	if _, err := client.UpdateService(user, &pb.UpdateServiceRequest{ServiceId: id, AllowUserControl: new(true), ServiceName: new("mem")}); err != nil {
		t.Fatal(err)
	}
	check(user, "agent", codes.NotFound)
	check(user, "mem", codes.OK)
	r.FastForward(91 * time.Second)
	check(user, "mem", codes.FailedPrecondition)
	if _, err := client.UpdateService(user, &pb.UpdateServiceRequest{ServiceId: id, Enabled: new(false)}); err != nil {
		t.Fatal(err)
	}
	check(user, "mem", codes.PermissionDenied)
}
