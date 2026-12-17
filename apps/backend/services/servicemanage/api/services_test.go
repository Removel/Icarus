package main

import (
	"context"
	"strings"
	"testing"

	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"google.golang.org/grpc"
)

func (c *serviceClient) CreateService(ctx context.Context, in *pb.CreateServiceRequest, _ ...grpc.CallOption) (*pb.CreateServiceResponse, error) {
	return &pb.CreateServiceResponse{Service: &pb.Service{ServiceId: testID, ServiceName: in.ServiceName, Enabled: true}, Keys: &pb.ServiceKeys{ServiceKey: "sk_new"}}, c.record(ctx, in)
}

func (c *serviceClient) ListServices(ctx context.Context, in *pb.Empty, _ ...grpc.CallOption) (*pb.ServiceList, error) {
	return &pb.ServiceList{Items: []*pb.Service{{ServiceId: testID, ServiceName: "agent"}}}, c.record(ctx, in)
}

func (c *serviceClient) GetService(ctx context.Context, in *pb.ServiceRequest, _ ...grpc.CallOption) (*pb.ServiceDetail, error) {
	return &pb.ServiceDetail{Service: &pb.Service{ServiceId: in.ServiceId, Online: true}, LastHeartbeatAt: "2026-12-17T10:00:00Z", Capabilities: []*pb.Capability{{Name: "read", Description: "读取", Parameters: `{"type":"object"}`}}}, c.record(ctx, in)
}

func (c *serviceClient) UpdateService(ctx context.Context, in *pb.UpdateServiceRequest, _ ...grpc.CallOption) (*pb.UpdateServiceResponse, error) {
	return &pb.UpdateServiceResponse{Service: &pb.Service{ServiceId: in.ServiceId}}, c.record(ctx, in)
}

func (c *serviceClient) DeleteService(ctx context.Context, in *pb.ServiceRequest, _ ...grpc.CallOption) (*pb.Empty, error) {
	return &pb.Empty{}, c.record(ctx, in)
}

func (c *serviceClient) ResetServiceKey(ctx context.Context, in *pb.ResetServiceKeyRequest, _ ...grpc.CallOption) (*pb.ResetServiceKeyResponse, error) {
	return &pb.ResetServiceKeyResponse{Key: "uk_new"}, c.record(ctx, in)
}

func TestServiceManagementHTTP(t *testing.T) {
	client := &serviceClient{}
	h := serviceRoutes(t, client)
	call := func(method, path, body string) string {
		t.Helper()
		before := client.calls
		data := requestService(t, h, method, path, body, 0, "Bearer uk_source")
		if client.calls != before+1 || len(client.auth) != 1 || client.auth[0] != "Bearer uk_source" {
			t.Fatal("应仅调用一次业务 RPC 并传递用户凭据")
		}
		return data
	}
	path := "/services/" + testID
	data := call("POST", "/services", `{"service_name":"agent","url":"https://agent.test","allow_user_control":true}`)
	create := client.request.(*pb.CreateServiceRequest)
	if create.ServiceName != "agent" || !create.AllowUserControl || create.Url != "https://agent.test" || !strings.Contains(data, `"service_key":"sk_new"`) || strings.Contains(data, "agent_key") {
		t.Fatal("注册参数或一次性凭据错误")
	}
	data = call("GET", "/services", "")
	if !strings.Contains(data, `"online":false`) || !strings.Contains(data, `"enabled":false`) || strings.Contains(data, "keys") {
		t.Fatal("列表缺少显式状态或包含凭据")
	}
	data = call("GET", path, "")
	if client.request.(*pb.ServiceRequest).ServiceId != testID || !strings.Contains(data, `"parameters":{"type":"object"}`) || !strings.Contains(data, "last_heartbeat_at") {
		t.Fatal("详情应返回目标服务及结构化能力声明")
	}
	data = call("PATCH", path, `{"enabled":false,"url":"","allow_agent_control":false}`)
	patch := client.request.(*pb.UpdateServiceRequest)
	if patch.ServiceId != testID || patch.Enabled == nil || *patch.Enabled || patch.Url == nil || *patch.Url != "" || patch.AllowAgentControl == nil || *patch.AllowAgentControl || patch.AllowUserControl != nil || patch.ServiceName != nil || strings.Contains(data, `"keys"`) {
		t.Fatal("PATCH 未区分省略字段与显式零值，或重新返回了凭据")
	}
	for kind, want := range map[string]pb.KeyType{"user": pb.KeyType_KEY_TYPE_USER, "service": pb.KeyType_KEY_TYPE_SERVICE, "agent": pb.KeyType_KEY_TYPE_AGENT} {
		data = call("POST", path+"/keys/reset", `{"key_type":"`+kind+`"}`)
		reset := client.request.(*pb.ResetServiceKeyRequest)
		if reset.ServiceId != testID || reset.KeyType != want || data != `{"key":"uk_new"}` {
			t.Fatal("重置凭据参数或响应错误")
		}
	}
	if call("DELETE", path, "") != "null" || client.request.(*pb.ServiceRequest).ServiceId != testID {
		t.Fatal("删除服务参数或响应错误")
	}
}
