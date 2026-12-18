package logic_test

import (
	"testing"

	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/testutil"
	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestManagementGrantRollback(t *testing.T) {
	s, c, r := testutil.ManagementFixture(t)
	ctx := t.Context()
	created, err := s.CreateService(ctx, &pb.CreateServiceRequest{ServiceName: "events"})
	if err != nil {
		t.Fatal(err)
	}
	id := created.Service.ServiceId
	saved := c.KeyCipher
	c.KeyCipher = nil
	if _, err := s.UpdateService(ctx, &pb.UpdateServiceRequest{ServiceId: id, Url: new("https://example.test"), AllowAgentControl: new(true)}); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("缺少加密密钥不得签发 Agent Key：%v", err)
	}
	if _, err := s.UpdateService(ctx, &pb.UpdateServiceRequest{ServiceId: id, AllowUserControl: new(true)}); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("缺少加密密钥不得签发 User Key：%v", err)
	}
	c.KeyCipher = saved
	r.SetError("ERR unavailable")
	if _, err := s.UpdateService(ctx, &pb.UpdateServiceRequest{ServiceId: id, AllowUserControl: new(true)}); status.Code(err) != codes.Unavailable {
		t.Fatalf("Redis 故障应返回 Unavailable：%v", err)
	}
	row, err := c.Services.Get(ctx, id)
	if err != nil || row.UserKeyHash != nil || row.UserKeyEncrypted != nil || row.AllowUserControl || row.AllowAgentControl || row.URL != nil {
		t.Fatalf("授权失败不得留下无法交付的 Key 或部分更新：%v", err)
	}
}
