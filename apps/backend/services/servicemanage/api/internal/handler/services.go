package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/rest/pathvar"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type services struct{ client pb.ServiceManageClient }

func RegisterServices(server *rest.Server, client pb.ServiceManageClient) {
	s := services{client}
	server.AddRoutes([]rest.Route{
		{Method: http.MethodPost, Path: "/services", Handler: serviceHandler(s.create)},
		{Method: http.MethodGet, Path: "/services", Handler: serviceHandler(s.list)},
		{Method: http.MethodGet, Path: "/services/:service_id", Handler: serviceHandler(s.get)},
		{Method: http.MethodPatch, Path: "/services/:service_id", Handler: serviceHandler(s.update)},
		{Method: http.MethodDelete, Path: "/services/:service_id", Handler: serviceHandler(s.delete)},
		{Method: http.MethodPost, Path: "/services/:service_id/keys/reset", Handler: serviceHandler(s.reset)},
		{Method: http.MethodPost, Path: "/services/status", Handler: serviceHandler(s.report)},
		{Method: http.MethodPost, Path: "/services/offline", Handler: serviceHandler(s.offline)},
		{Method: http.MethodGet, Path: "/tools", Handler: serviceHandler(s.listTools)},
		{Method: http.MethodPost, Path: "/tools/call", Handler: serviceHandler(s.callTool)},
	})
}

func serviceHandler(call func(context.Context, *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// 注册、授权及重置响应可能含一次性明文凭据。
		w.Header().Set("Cache-Control", "no-store")
		auth := r.Header.Values("Authorization")
		var data any
		var err error
		if len(auth) != 1 || strings.TrimSpace(auth[0]) == "" {
			err = status.Error(codes.Unauthenticated, "缺少唯一的认证凭据")
		} else {
			ctx := metadata.NewOutgoingContext(r.Context(), metadata.Pairs("authorization", auth[0]))
			data, err = call(ctx, r)
		}
		code, message := serviceResult(err)
		if err != nil {
			data = nil
		}
		httpx.OkJsonCtx(r.Context(), w, map[string]any{"code": code, "message": message, "data": data})
	}
}

var (
	errBody    = errors.New("请求体格式错误")
	errMissing = errors.New("缺少必要参数")
)

// 只接收一个 JSON 对象；路径 ID 和身份信息不能通过请求体覆盖。
func decodeBody(r *http.Request, dst any) error {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&dst); err != nil || dst == nil || decoder.Decode(new(any)) != io.EOF {
		return errBody
	}
	return nil
}

func serviceResult(err error) (int, string) {
	if err == errMissing {
		return 100002, errMissing.Error()
	}
	if err == errBody {
		return 100003, errBody.Error()
	}
	switch status.Code(err) {
	case codes.OK:
		return 0, "success"
	case codes.InvalidArgument:
		return 100001, "参数不合法"
	case codes.Unauthenticated:
		return 100006, "未认证或凭据无效"
	case codes.PermissionDenied:
		return 100007, "无权执行此操作"
	case codes.NotFound:
		return 300001, "服务不存在"
	case codes.AlreadyExists:
		return 300002, "服务名称或凭据已存在"
	case codes.FailedPrecondition:
		return 300003, "服务当前不满足操作条件"
	case codes.DeadlineExceeded:
		return 900003, "操作超时"
	case codes.Internal:
		return 900001, "服务内部错误"
	default:
		return 900002, "服务暂不可用"
	}
}

func (s services) create(ctx context.Context, r *http.Request) (any, error) {
	var in pb.CreateServiceRequest
	if err := decodeBody(r, &in); err != nil {
		return nil, err
	}
	out, err := s.client.CreateService(ctx, &in)
	if err != nil {
		return nil, err
	}
	return registration{Service: view(out.Service), Keys: out.Keys}, nil
}

func (s services) list(ctx context.Context, _ *http.Request) (any, error) {
	out, err := s.client.ListServices(ctx, &pb.Empty{})
	if err != nil {
		return nil, err
	}
	items := make([]serviceView, len(out.Items))
	for i, item := range out.Items {
		items[i] = view(item)
	}
	return map[string]any{"items": items}, nil
}

func (s services) get(ctx context.Context, r *http.Request) (any, error) {
	out, err := s.client.GetService(ctx, &pb.ServiceRequest{ServiceId: pathvar.Vars(r)["service_id"]})
	if err != nil {
		return nil, err
	}
	caps, err := capabilityViews(out.Capabilities)
	if err != nil {
		return nil, err
	}
	return map[string]any{"service": view(out.Service), "capabilities": caps, "last_heartbeat_at": out.LastHeartbeatAt}, nil
}

func capabilityViews(items []*pb.Capability) ([]capability, error) {
	caps := make([]capability, len(items))
	for i, item := range items {
		params := json.RawMessage(item.Parameters)
		if !json.Valid(params) {
			return nil, status.Error(codes.Internal, "能力声明格式错误")
		}
		caps[i] = capability{Name: item.Name, Description: item.Description, Parameters: params}
	}
	return caps, nil
}

func (s services) update(ctx context.Context, r *http.Request) (any, error) {
	var patch struct {
		Name              *string `json:"service_name"`
		URL               *string `json:"url"`
		AllowAgentControl *bool   `json:"allow_agent_control"`
		AllowUserControl  *bool   `json:"allow_user_control"`
		Enabled           *bool   `json:"enabled"`
	}
	if err := decodeBody(r, &patch); err != nil {
		return nil, err
	}
	if patch.Name == nil && patch.URL == nil && patch.AllowAgentControl == nil && patch.AllowUserControl == nil && patch.Enabled == nil {
		return nil, errMissing
	}
	out, err := s.client.UpdateService(ctx, &pb.UpdateServiceRequest{
		ServiceId: pathvar.Vars(r)["service_id"], ServiceName: patch.Name, Url: patch.URL,
		AllowAgentControl: patch.AllowAgentControl, AllowUserControl: patch.AllowUserControl, Enabled: patch.Enabled,
	})
	if err != nil {
		return nil, err
	}
	return registration{Service: view(out.Service), Keys: out.Keys}, nil
}

func (s services) delete(ctx context.Context, r *http.Request) (any, error) {
	_, err := s.client.DeleteService(ctx, &pb.ServiceRequest{ServiceId: pathvar.Vars(r)["service_id"]})
	return nil, err
}

func (s services) reset(ctx context.Context, r *http.Request) (any, error) {
	var body struct {
		KeyType string `json:"key_type"`
	}
	if err := decodeBody(r, &body); err != nil {
		return nil, err
	}
	var kind pb.KeyType
	switch body.KeyType {
	case "service":
		kind = pb.KeyType_KEY_TYPE_SERVICE
	case "user":
		kind = pb.KeyType_KEY_TYPE_USER
	case "agent":
		kind = pb.KeyType_KEY_TYPE_AGENT
	default:
		return nil, status.Error(codes.InvalidArgument, "凭据类型无效")
	}
	return s.client.ResetServiceKey(ctx, &pb.ResetServiceKeyRequest{ServiceId: pathvar.Vars(r)["service_id"], KeyType: kind})
}

func (s services) report(ctx context.Context, r *http.Request) (any, error) {
	var body struct {
		Capabilities []capability `json:"capabilities"`
	}
	if err := decodeBody(r, &body); err != nil {
		return nil, err
	}
	// 只有显式空数组才能清空能力，漏传或 null 不应覆盖上一次心跳。
	if body.Capabilities == nil {
		return nil, errMissing
	}
	caps := make([]*pb.Capability, len(body.Capabilities))
	for i, item := range body.Capabilities {
		caps[i] = &pb.Capability{Name: item.Name, Description: item.Description, Parameters: string(item.Parameters)}
	}
	_, err := s.client.ReportStatus(ctx, &pb.ReportStatusRequest{Capabilities: caps})
	return nil, err
}

func (s services) offline(ctx context.Context, r *http.Request) (any, error) {
	if r.ContentLength != 0 {
		if err := decodeBody(r, &struct{}{}); err != nil {
			return nil, err
		}
	}
	_, err := s.client.Offline(ctx, &pb.Empty{})
	return nil, err
}
