package main

import (
	"context"
	"strings"
	"testing"

	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"google.golang.org/grpc"
)

func (c *serviceClient) ReportStatus(ctx context.Context, in *pb.ReportStatusRequest, _ ...grpc.CallOption) (*pb.Empty, error) {
	return &pb.Empty{}, c.record(ctx, in)
}

func (c *serviceClient) Offline(ctx context.Context, in *pb.Empty, _ ...grpc.CallOption) (*pb.Empty, error) {
	return &pb.Empty{}, c.record(ctx, in)
}

func TestServiceStatusHTTP(t *testing.T) {
	client := &serviceClient{}
	h := serviceRoutes(t, client)
	for _, body := range []string{`{"capabilities":[{"name":"read","description":"读取","parameters":{"type":"object","minProperties":0}}]}`, `{"capabilities":[]}`} {
		data := requestService(t, h, "POST", "/services/status", body, 0, "Bearer sk_source")
		caps := client.request.(*pb.ReportStatusRequest).Capabilities
		if data != "null" || len(client.auth) != 1 || client.auth[0] != "Bearer sk_source" {
			t.Fatal("心跳凭据或响应错误")
		}
		if strings.Contains(body, "read") {
			if len(caps) != 1 || caps[0].Name != "read" || caps[0].Parameters != `{"type":"object","minProperties":0}` {
				t.Fatal("参数 Schema 应原样转换为 RPC 文本")
			}
		} else if len(caps) != 0 {
			t.Fatal("空能力列表不能沿用旧能力")
		}
	}
	if requestService(t, h, "POST", "/services/offline", "", 0, "Bearer sk_source") != "null" || client.calls != 3 || client.auth[0] != "Bearer sk_source" {
		t.Fatal("主动下线调用错误")
	}
}
