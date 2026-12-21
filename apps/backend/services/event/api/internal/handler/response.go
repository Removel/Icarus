package handler

import (
	"context"
	"errors"
	"net/http"

	pb "github.com/Removel/Icarus/apps/backend/services/event/rpc/eventpb"

	"github.com/zeromicro/go-zero/rest/httpx"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// HTTP 详情保留未发生的时间和处理结果为 null，空元数据为对象。
type eventDetail struct {
	Event           eventView       `json:"event"`
	Result          *pb.EventResult `json:"result"`
	TargetServiceID *string         `json:"target_service_id"`
	DeliveryStatus  string          `json:"delivery_status"`
	CreatedAt       string          `json:"created_at"`
	DeliveredAt     *string         `json:"delivered_at"`
	CompletedAt     *string         `json:"completed_at"`
	UpdatedAt       string          `json:"updated_at"`
}

type eventView struct {
	*pb.IncomingEvent
	Metadata map[string]string `json:"metadata"`
}

func detail(in *pb.EventDetail) eventDetail {
	metadata := in.Event.GetMetadata()
	if metadata == nil {
		metadata = map[string]string{}
	}
	return eventDetail{
		Event: eventView{IncomingEvent: in.Event, Metadata: metadata}, Result: in.Result,
		TargetServiceID: in.TargetServiceId, DeliveryStatus: in.DeliveryStatus,
		CreatedAt: in.CreatedAt, DeliveredAt: in.DeliveredAt, CompletedAt: in.CompletedAt, UpdatedAt: in.UpdatedAt,
	}
}

func respond(w http.ResponseWriter, r *http.Request, data any, err error) {
	code, message := 0, "success"
	if err != nil {
		data = nil
		code, message = errorCode(err)
	}
	httpx.OkJsonCtx(r.Context(), w, map[string]any{"code": code, "message": message, "data": data})
}

func errorCode(err error) (int, string) {
	if errors.Is(err, errBody) {
		return 100003, errBody.Error()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return 900003, "操作超时"
	}
	switch status.Code(err) {
	case codes.InvalidArgument:
		return 100001, "参数不合法"
	case codes.Unauthenticated:
		return 100006, "未认证或凭据无效"
	case codes.PermissionDenied:
		return 100007, "无权执行此操作"
	case codes.NotFound:
		return 300001, "事件不存在"
	case codes.AlreadyExists:
		return 300002, "提交标识已用于不同的请求"
	case codes.DeadlineExceeded:
		return 900003, "操作超时"
	case codes.Internal:
		return 900001, "服务内部错误"
	default:
		return 900002, "服务暂不可用"
	}
}
