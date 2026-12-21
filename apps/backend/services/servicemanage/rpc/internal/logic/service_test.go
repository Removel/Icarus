package logic_test

import (
	"strings"
	"testing"

	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/testutil"
	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestProxyServiceName(t *testing.T) {
	s, _, _ := testutil.ManagementFixture(t)
	ctx := t.Context()
	for _, name := range []string{"Agent", "a/b", "a b", "..", "services", "healthz"} {
		if _, err := s.CreateService(ctx, &pb.CreateServiceRequest{ServiceName: name}); status.Code(err) != codes.InvalidArgument {
			t.Fatalf("应拒绝非法或保留的路由名称 %q：%v", name, err)
		}
	}
	create := func(name string) (*pb.CreateServiceResponse, error) {
		return s.CreateService(ctx, &pb.CreateServiceRequest{ServiceName: name})
	}
	if _, err := create("agent"); err != nil {
		t.Fatal(err)
	}
	if _, err := create("agent"); status.Code(err) != codes.AlreadyExists {
		t.Fatalf("注册重名应返回 AlreadyExists：%v", err)
	}
	other, err := create("mem_1-test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateService(ctx, &pb.UpdateServiceRequest{ServiceId: other.Service.ServiceId, ServiceName: new("agent")}); status.Code(err) != codes.AlreadyExists {
		t.Fatalf("修改名称时也应拒绝重名：%v", err)
	}
}

func TestManagementValidation(t *testing.T) {
	s, _, _ := testutil.ManagementFixture(t)
	ctx := t.Context()
	for _, req := range []*pb.CreateServiceRequest{
		{ServiceName: " "}, {ServiceName: strings.Repeat("a", 129)},
		{ServiceName: "no-url", AllowAgentControl: true}, {ServiceName: "path", Url: "/tools"},
		{ServiceName: "scheme", Url: "ftp://example.test"}, {ServiceName: "userinfo", Url: "https://user@example.test"},
	} {
		if _, err := s.CreateService(ctx, req); status.Code(err) != codes.InvalidArgument {
			t.Fatalf("应拒绝非法注册参数：%v", err)
		}
	}
	if _, err := s.GetService(ctx, &pb.ServiceRequest{ServiceId: "bad"}); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("无效 ID：%v", err)
	}
	created, err := s.CreateService(ctx, &pb.CreateServiceRequest{ServiceName: "original"})
	if err != nil {
		t.Fatal(err)
	}
	id := created.Service.ServiceId
	if _, err := s.UpdateService(ctx, &pb.UpdateServiceRequest{ServiceId: id, ServiceName: new("renamed"), AllowAgentControl: new(true)}); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("开启控制前必须配置地址：%v", err)
	}
	if _, err := s.ResetServiceKey(ctx, &pb.ResetServiceKeyRequest{ServiceId: id}); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("不能重置未知凭据：%v", err)
	}
	list, err := s.ListServices(ctx, &pb.Empty{})
	if err != nil || len(list.Items) != 1 || list.Items[0].ServiceName != "original" || list.Items[0].Online {
		t.Fatalf("无效请求不得改变注册记录：%v", err)
	}
}
