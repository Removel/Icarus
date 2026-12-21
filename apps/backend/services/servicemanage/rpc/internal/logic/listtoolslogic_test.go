package logic_test

import (
	"context"
	"testing"
	"time"

	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"google.golang.org/grpc/metadata"
)

func TestListTools(t *testing.T) {
	client, sensor, r := statusFixture(t)
	ctx := t.Context()
	user := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+sensor.Keys.UserKey)
	service := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+sensor.Keys.ServiceKey)
	if _, err := client.ReportStatus(service, &pb.ReportStatusRequest{Capabilities: []*pb.Capability{{Name: "private", Description: "未授权", Parameters: `{}`}}}); err != nil {
		t.Fatal(err)
	}
	a := registerToolService(t, client, user, "meter-a", "https://a.example.test")
	b := registerToolService(t, client, user, "meter-b", "https://b.example.test")
	for _, caller := range []context.Context{ctx, user, service} {
		if _, err := client.ListTools(caller, &pb.Empty{}); err == nil {
			t.Fatal("只有 Agent 服务身份能读取可调用工具")
		}
	}
	ctx = agentContext(t, client, user)
	list, err := client.ListTools(ctx, &pb.Empty{})
	if err != nil || len(list.GetItems()) != 2 {
		t.Fatalf("仅应返回两个允许控制的服务：%v", err)
	}
	want := map[string]string{a.Service.ServiceId: "meter-a", b.Service.ServiceId: "meter-b"}
	for _, group := range list.Items {
		if group.ServiceName == "" || group.ServiceName != want[group.ServiceId] || len(group.Capabilities) != 1 || group.Capabilities[0].Name != "read" {
			t.Fatal("不同服务的同名工具必须按服务 ID 分组")
		}
		delete(want, group.ServiceId)
	}
	bctx := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+b.Keys.ServiceKey)
	if _, err := client.ReportStatus(bctx, &pb.ReportStatusRequest{}); err != nil {
		t.Fatal(err)
	}
	list, err = client.ListTools(ctx, &pb.Empty{})
	if err != nil || len(list.GetItems()) != 1 || list.Items[0].ServiceId != a.Service.ServiceId {
		t.Fatalf("空能力服务不应被列出：%v", err)
	}
	r.FastForward(91 * time.Second)
	if list, err := client.ListTools(ctx, &pb.Empty{}); err != nil || len(list.GetItems()) != 0 {
		t.Fatalf("过期能力仍可见：%v", err)
	}
}
