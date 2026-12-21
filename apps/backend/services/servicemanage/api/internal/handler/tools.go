package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"
	"github.com/zeromicro/go-zero/zrpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s services) listTools(ctx context.Context, _ *http.Request) (any, error) {
	out, err := s.client.ListTools(ctx, &pb.Empty{})
	if err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0, len(out.Items))
	for _, group := range out.Items {
		caps, err := capabilityViews(group.Capabilities)
		if err != nil {
			return nil, err
		}
		items = append(items, map[string]any{
			"service_id": group.ServiceId, "service_name": group.ServiceName, "capabilities": caps,
		})
	}
	return map[string]any{"items": items}, nil
}

func (s services) callTool(ctx context.Context, r *http.Request) (any, error) {
	var body struct {
		ID        string          `json:"id"`
		ServiceID string          `json:"service_id"`
		ToolName  string          `json:"tool_name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := decodeBody(r, &body); err != nil {
		return nil, err
	}
	// 保留原始 JSON 的整数精度；能力声明及参数由 RPC 按最新心跳校验。
	if len(body.Arguments) == 0 || body.Arguments[0] != '{' {
		return nil, errBody
	}
	out, err := s.client.CallTool(ctx, &pb.CallToolRequest{
		Id: body.ID, ServiceId: body.ServiceID, ToolName: body.ToolName, Arguments: string(body.Arguments),
	}, zrpc.WithCallTimeout(30*time.Second))
	if err != nil {
		return nil, err
	}
	output := json.RawMessage(out.Output)
	if !json.Valid(output) {
		return nil, status.Error(codes.Internal, "工具响应格式错误")
	}
	return map[string]any{"success": out.Success, "output": output, "error": out.Error}, nil
}
