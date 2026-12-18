package logic_test

import (
	"bytes"
	"testing"

	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/testutil"
	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestManagementLifecycle(t *testing.T) {
	s, c, r := testutil.ManagementFixture(t)
	ctx := t.Context()
	created, err := s.CreateService(ctx, &pb.CreateServiceRequest{ServiceName: "sensor"})
	if err != nil || created.Keys.UserKey != "" || created.Keys.AgentKey != "" {
		t.Fatalf("纯事件源只能签发 Service Key：%v", err)
	}
	id := created.Service.ServiceId
	req := &pb.ServiceRequest{ServiceId: id}
	if _, err := s.ResetServiceKey(ctx, &pb.ResetServiceKeyRequest{ServiceId: id, KeyType: pb.KeyType_KEY_TYPE_USER}); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("不能通过重置签发未开通过的凭据：%v", err)
	}
	caps := []*pb.Capability{{Name: "read"}}
	if err := c.Statuses.Report(ctx, id, caps); err != nil {
		t.Fatal(err)
	}
	detail, err := s.GetService(ctx, req)
	if err != nil || !detail.Service.Online || len(detail.Capabilities) != 1 || detail.Capabilities[0].Name != "read" || detail.LastHeartbeatAt == "" {
		t.Fatalf("未开放 Agent 权限时仍应能查看在线能力：%v", err)
	}
	list, err := s.ListServices(ctx, &pb.Empty{})
	if err != nil || len(list.Items) != 1 || !list.Items[0].Online {
		t.Fatalf("列表未合并在线状态：%v", err)
	}
	grant := &pb.UpdateServiceRequest{ServiceId: id, Url: new("https://example.test"), AllowAgentControl: new(true), AllowUserControl: new(true)}
	first, err := s.UpdateService(ctx, grant)
	if err != nil || !first.Service.Online || first.Keys.GetServiceKey() != "" {
		t.Fatalf("首次授权错误：%v", err)
	}
	checkKey(t, first.Keys.GetUserKey(), "uk_")
	checkKey(t, first.Keys.GetAgentKey(), "ak_")
	before, err := c.Services.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	closed, err := s.UpdateService(ctx, &pb.UpdateServiceRequest{ServiceId: id, AllowAgentControl: new(false), AllowUserControl: new(false), Url: new("")})
	if err != nil || closed.Keys != nil || closed.Service.Url != "" || closed.Service.AllowAgentControl || closed.Service.AllowUserControl {
		t.Fatalf("应支持显式清空 URL 和关闭权限：%v", err)
	}
	again, err := s.UpdateService(ctx, grant)
	if err != nil || again.Keys != nil {
		t.Fatalf("重新授权不得重发明文凭据：%v", err)
	}
	after, err := c.Services.Get(ctx, id)
	if err != nil || after.UserKeyHash == nil || *after.UserKeyHash != *before.UserKeyHash ||
		len(before.UserKeyEncrypted) == 0 || !bytes.Equal(after.UserKeyEncrypted, before.UserKeyEncrypted) ||
		!bytes.Equal(after.AgentKeyEncrypted, before.AgentKeyEncrypted) {
		t.Fatal("重新授权必须保留原凭据")
	}
	disabled, err := s.UpdateService(ctx, &pb.UpdateServiceRequest{ServiceId: id, Enabled: new(false)})
	if err != nil || disabled.Service.Enabled || disabled.Service.Online || len(r.Keys()) != 0 {
		t.Fatalf("禁用应清除在线状态：%v", err)
	}
	if _, err := s.UpdateService(ctx, &pb.UpdateServiceRequest{ServiceId: id, Enabled: new(true)}); err != nil {
		t.Fatal(err)
	}
	if err := c.Statuses.Report(ctx, id, caps); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteService(ctx, req); err != nil || len(r.Keys()) != 0 {
		t.Fatalf("删除服务未清除状态：%v", err)
	}
	if _, err := s.GetService(ctx, req); status.Code(err) != codes.NotFound {
		t.Fatalf("删除后应返回 NotFound：%v", err)
	}
}
