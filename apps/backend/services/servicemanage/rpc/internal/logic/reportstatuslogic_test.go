package logic_test

import (
	"testing"
	"time"

	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestStatusRPC(t *testing.T) {
	client, created, r := statusFixture(t)
	service := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+created.Keys.ServiceKey, "service_id", "untrusted-id")
	user := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+created.Keys.UserKey)
	id := created.Service.ServiceId
	key := "service:{" + id + "}:status"
	req := &pb.ReportStatusRequest{Capabilities: []*pb.Capability{{
		Name: "read", Description: "读取数据", Parameters: `{"$defs":{"args":{"type":"object"}},"$ref":"#/$defs/args"}`,
	}}}
	if _, err := client.ReportStatus(service, req); err != nil {
		t.Fatal(err)
	}
	if r.TTL(key) != 90*time.Second || len(r.Keys()) != 1 {
		t.Fatal("心跳只应刷新凭据所属服务的状态")
	}
	detail := func() *pb.ServiceDetail {
		t.Helper()
		out, err := client.GetService(user, &pb.ServiceRequest{ServiceId: id})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := detail(); !got.Service.Online || got.Service.AllowAgentControl || len(got.Capabilities) != 1 || got.Capabilities[0].Name != "read" || got.LastHeartbeatAt == "" {
		t.Fatal("未开启 Agent 控制也能上报能力")
	}
	r.FastForward(time.Minute)
	if _, err := client.ReportStatus(service, &pb.ReportStatusRequest{}); err != nil {
		t.Fatal(err)
	}
	if got := detail(); !got.Service.Online || len(got.Capabilities) != 0 || r.TTL(key) != 90*time.Second {
		t.Fatal("空心跳应清空旧能力并续期")
	}
	if _, err := client.Offline(user, &pb.Empty{}); status.Code(err) != codes.PermissionDenied || !r.Exists(key) {
		t.Fatalf("用户凭据不能下线服务：%v", err)
	}
	for range 2 {
		if _, err := client.Offline(service, &pb.Empty{}); err != nil || r.Exists(key) {
			t.Fatalf("主动下线应幂等：%v", err)
		}
	}
	if _, err := client.ReportStatus(service, req); err != nil {
		t.Fatal(err)
	}
	r.FastForward(91 * time.Second)
	if got := detail(); got.Service.Online || got.LastHeartbeatAt != "" || len(got.Capabilities) != 0 || got.Service.UpdatedAt != created.Service.UpdatedAt {
		t.Fatal("心跳过期后应清除状态，注册信息不变")
	}
}

func TestInvalidStatusPreservesHeartbeat(t *testing.T) {
	client, created, r := statusFixture(t)
	ctx := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+created.Keys.ServiceKey)
	key := "service:{" + created.Service.ServiceId + "}:status"
	valid := &pb.Capability{Name: "read", Description: "读取数据", Parameters: `{"type":"object"}`}
	if _, err := client.ReportStatus(ctx, &pb.ReportStatusRequest{Capabilities: []*pb.Capability{valid}}); err != nil {
		t.Fatal(err)
	}
	r.FastForward(time.Minute)
	before, err := r.Get(key)
	if err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []*pb.Capability{
		valid,
		{Name: " ", Description: "空名称", Parameters: `{}`},
		{Name: "other", Description: "\t", Parameters: `{}`},
		{Name: "other", Description: "缺少参数"},
		{Name: "other", Description: "非法 JSON", Parameters: `{`},
		{Name: "other", Description: "非法 Schema", Parameters: `{"type":"bogus"}`},
		{Name: "other", Description: "非法嵌套规则", Parameters: `{"properties":{"x":{"required":true}}}`},
		{Name: "other", Description: "外部引用", Parameters: `{"$ref":"https://example.invalid/schema"}`},
	} {
		_, err := client.ReportStatus(ctx, &pb.ReportStatusRequest{Capabilities: []*pb.Capability{valid, invalid}})
		if status.Code(err) != codes.InvalidArgument {
			t.Fatalf("应拒绝整批上报 %q：%v", invalid.Description, err)
		}
		if after, err := r.Get(key); err != nil || after != before || r.TTL(key) != 30*time.Second {
			t.Fatalf("无效上报 %q 不应改变原状态或续期", invalid.Description)
		}
	}
}

func TestStatusStoreUnavailable(t *testing.T) {
	client, created, r := statusFixture(t)
	ctx := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+created.Keys.ServiceKey)
	r.SetError("ERR unavailable")
	if _, err := client.ReportStatus(ctx, &pb.ReportStatusRequest{}); status.Code(err) != codes.Unavailable {
		t.Fatalf("心跳写入失败应返回 Unavailable：%v", err)
	}
	if _, err := client.Offline(ctx, &pb.Empty{}); status.Code(err) != codes.Unavailable {
		t.Fatalf("下线失败应返回 Unavailable：%v", err)
	}
}
