package logic_test

import (
	"testing"
	"time"

	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestResolveEventTarget(t *testing.T) {
	client, source, r := statusFixture(t)
	ctx := t.Context()
	user := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+source.Keys.UserKey)
	resolve := func(name string, want codes.Code) *pb.ResolveEventTargetResponse {
		t.Helper()
		out, err := client.ResolveEventTarget(ctx, &pb.ResolveEventTargetRequest{ServiceName: name})
		if status.Code(err) != want {
			t.Fatalf("解析 %q 期望 %v，实际 %v", name, want, err)
		}
		return out
	}
	resolve("", codes.InvalidArgument)
	resolve("agent", codes.NotFound)
	resolve("sensor", codes.FailedPrecondition)
	target, err := client.CreateService(user, &pb.CreateServiceRequest{ServiceName: "agent", Url: "http://agent:9000"})
	if err != nil {
		t.Fatal(err)
	}
	resolve("agent", codes.FailedPrecondition)
	service := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+target.Keys.ServiceKey)
	if _, err := client.ReportStatus(service, &pb.ReportStatusRequest{}); err != nil {
		t.Fatal(err)
	}
	out := resolve("agent", codes.OK)
	if out.ServiceId != target.Service.ServiceId || out.Url != target.Service.Url {
		t.Fatal("没有控制权限或工具的在线服务也应能作为事件投递目标")
	}
	if _, err := client.UpdateService(user, &pb.UpdateServiceRequest{ServiceId: out.ServiceId, AllowUserControl: new(true)}); err != nil {
		t.Fatal(err)
	}
	if out.AllowUserControl || !resolve("agent", codes.OK).AllowUserControl {
		t.Fatal("投递器需要区分普通事件目标和允许用户聊天的目标")
	}
	r.FastForward(91 * time.Second)
	resolve("agent", codes.FailedPrecondition)
	if _, err := client.UpdateService(user, &pb.UpdateServiceRequest{ServiceId: out.ServiceId, Enabled: new(false)}); err != nil {
		t.Fatal(err)
	}
	resolve("agent", codes.PermissionDenied)
}
