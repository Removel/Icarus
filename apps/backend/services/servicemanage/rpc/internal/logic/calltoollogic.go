package logic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/svc"
	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type CallToolLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewCallToolLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CallToolLogic {
	return &CallToolLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *CallToolLogic) CallTool(in *pb.CallToolRequest) (*pb.CallToolResponse, error) {
	if err := requireAgent(l.ctx); err != nil {
		return nil, err
	}
	id, err := serviceID(in.GetServiceId())
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Id) == "" || strings.TrimSpace(in.ToolName) == "" {
		return nil, status.Error(codes.InvalidArgument, "工具调用 ID 和名称不能为空")
	}
	row, err := l.svcCtx.Services.Get(l.ctx, id)
	if err != nil {
		return nil, serviceError(err)
	}
	if !row.Enabled || !row.AllowAgentControl {
		return nil, status.Error(codes.PermissionDenied, "服务已禁用或不允许 Agent 操作")
	}
	state, err := l.svcCtx.Statuses.Get(l.ctx, id)
	if err != nil {
		return nil, serviceError(err)
	}
	if state == nil {
		return nil, status.Error(codes.FailedPrecondition, "服务离线")
	}
	body, err := toolRequest(in, state.Capabilities)
	if err != nil {
		return nil, err
	}
	if row.URL == nil || l.svcCtx.KeyCipher == nil {
		return nil, status.Error(codes.FailedPrecondition, "服务地址或 Agent Key 加密配置缺失")
	}
	key, err := l.svcCtx.KeyCipher.Open(nil, nil, row.AgentKeyEncrypted, []byte(id))
	if err != nil {
		return nil, status.Error(codes.FailedPrecondition, "无法解密服务的 Agent Key")
	}
	return forwardTool(l.ctx, *row.URL, key, body)
}

func toolRequest(in *pb.CallToolRequest, capabilities []*pb.Capability) ([]byte, error) {
	var tool *pb.Capability
	for _, capability := range capabilities {
		if capability.GetName() == in.ToolName {
			tool = capability
			break
		}
	}
	if tool == nil {
		return nil, status.Error(codes.NotFound, "服务当前未声明该工具")
	}
	schema, err := compileParameters(tool.Parameters)
	if err != nil {
		return nil, status.Error(codes.FailedPrecondition, "工具参数声明无效")
	}
	value, err := jsonschema.UnmarshalJSON(strings.NewReader(in.Arguments))
	args, ok := value.(map[string]any)
	if err != nil || !ok || schema.Validate(args) != nil {
		return nil, status.Error(codes.InvalidArgument, "工具参数必须是符合能力声明的 JSON 对象")
	}
	// 只转发已校验的对象，保留 json.Number 数值精度。
	return json.Marshal(struct {
		ID        string         `json:"id"`
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}{in.Id, in.ToolName, args})
}

var toolClient = &http.Client{
	Timeout: 30 * time.Second,
	// 不向重定向目标转发凭据，也不重复执行工具。
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func forwardTool(ctx context.Context, baseURL string, key, body []byte) (*pb.CallToolResponse, error) {
	endpoint := strings.TrimRight(baseURL, "/") + "/tools/call"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, status.Error(codes.FailedPrecondition, "服务地址无效")
	}
	req.Header.Set("Authorization", "Bearer "+string(key))
	req.Header.Set("Content-Type", "application/json")
	resp, err := toolClient.Do(req)
	if err != nil {
		return nil, toolTransportError(err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusBadRequest:
		return nil, status.Error(codes.InvalidArgument, "服务拒绝了工具参数")
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, status.Error(codes.PermissionDenied, "服务拒绝了 Agent 调用")
	case http.StatusNotFound:
		return nil, status.Error(codes.NotFound, "服务未找到该工具")
	case http.StatusRequestTimeout, http.StatusGatewayTimeout:
		return nil, status.Error(codes.DeadlineExceeded, "工具调用超时")
	default:
		return nil, status.Error(codes.Unavailable, "目标服务不可用")
	}
	// 限制响应读取量，避免接入服务返回无限数据。
	const maxResponse = 4 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return nil, toolTransportError(err)
	}
	if len(data) > maxResponse {
		return nil, status.Error(codes.ResourceExhausted, "工具响应超过 4 MiB")
	}
	var result struct {
		Success *bool           `json:"success"`
		Output  json.RawMessage `json:"output"`
		Error   string          `json:"error"`
	}
	if err := json.Unmarshal(data, &result); err != nil || result.Success == nil || result.Output == nil {
		return nil, status.Error(codes.Unavailable, "目标服务返回的工具结果格式错误")
	}
	return &pb.CallToolResponse{Success: *result.Success, Output: string(result.Output), Error: result.Error}, nil
}

func toolTransportError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return status.FromContextError(err).Err()
	}
	return status.Error(codes.Unavailable, "工具请求失败")
}
