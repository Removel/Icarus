package main

import (
	"context"
	"strings"
	"testing"

	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"
	"google.golang.org/grpc"
)

func (c *serviceClient) ListTools(ctx context.Context, in *pb.Empty, _ ...grpc.CallOption) (*pb.ToolList, error) {
	return &pb.ToolList{Items: []*pb.ServiceTools{{ServiceId: testID, ServiceName: "meter", Capabilities: []*pb.Capability{
		{Name: "read", Description: "读取", Parameters: `{"type":"object"}`},
	}}}}, c.record(ctx, in)
}

func (c *serviceClient) CallTool(ctx context.Context, in *pb.CallToolRequest, _ ...grpc.CallOption) (*pb.CallToolResponse, error) {
	if in.Id == "busy" {
		return &pb.CallToolResponse{Output: "null", Error: "设备繁忙"}, c.record(ctx, in)
	}
	return &pb.CallToolResponse{Success: true, Output: `[9007199254740993,false]`}, c.record(ctx, in)
}

func TestAgentToolsHTTP(t *testing.T) {
	client := &serviceClient{}
	h := serviceRoutes(t, client)
	const auth = "Bearer sk_agent"
	requestService(t, h, "GET", "/tools", "", 100006)
	requestService(t, h, "POST", "/tools/call", `{"arguments":{},"url":"untrusted"}`, 100003, auth)
	requestService(t, h, "POST", "/tools/call", `{"arguments":"{}"}`, 100003, auth)
	data := requestService(t, h, "GET", "/tools", "", 0, auth)
	if client.calls != 1 || len(client.auth) != 1 || client.auth[0] != auth || !strings.Contains(data, `"parameters":{"type":"object"}`) || !strings.Contains(data, `"service_name":"meter"`) {
		t.Fatal("目录应透传调用方身份，并按服务返回结构化 Schema")
	}
	body := `{"id":"call_1","service_id":"` + testID + `","tool_name":"read","arguments":{"id":9007199254740993}}`
	data = requestService(t, h, "POST", "/tools/call", body, 0, auth)
	call := client.request.(*pb.CallToolRequest)
	if call.Id != "call_1" || call.ServiceId != testID || call.ToolName != "read" || call.Arguments != `{"id":9007199254740993}` || len(client.auth) != 1 || client.auth[0] != auth {
		t.Fatal("调用 ID、服务、工具名、参数精度或调用方身份未保留")
	}
	if !strings.Contains(data, `"output":[9007199254740993,false]`) || !strings.Contains(data, `"success":true`) {
		t.Fatal("工具输出不能转为字符串或浮点数")
	}
	data = requestService(t, h, "POST", "/tools/call", strings.Replace(body, "call_1", "busy", 1), 0, auth)
	if client.calls != 3 || !strings.Contains(data, `"success":false`) || !strings.Contains(data, `"output":null`) || !strings.Contains(data, `"error":"设备繁忙"`) {
		t.Fatal("业务失败应返回原始结果，不重试")
	}
}
