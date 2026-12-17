package handler

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	pb "github.com/Removel/Icarus/apps/backend/services/event/rpc/eventpb"

	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/rest/pathvar"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

type events struct{ client pb.EventClient }

func RegisterEvents(server *rest.Server, client pb.EventClient) {
	e := events{client}
	server.AddRoutes([]rest.Route{
		{Method: http.MethodPost, Path: "/events", Handler: eventHandler(e.report)},
		{Method: http.MethodGet, Path: "/events/:event_id", Handler: eventHandler(e.get)},
		{Method: http.MethodGet, Path: "/events", Handler: eventHandler(e.list)},
		{Method: http.MethodPost, Path: "/events/result", Handler: eventHandler(e.result)},
	})
}

func eventHandler(call func(context.Context, *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		auth := r.Header.Values("Authorization")
		if len(auth) != 1 || strings.TrimSpace(auth[0]) == "" {
			respond(w, r, nil, status.Error(codes.Unauthenticated, "缺少唯一的认证凭据"))
			return
		}
		// 身份和权限只由 RPC 校验，不转发 HTTP 调用方声明的服务身份。
		ctx := metadata.NewOutgoingContext(r.Context(), metadata.Pairs("authorization", auth[0]))
		data, err := call(ctx, r)
		respond(w, r, data, err)
	}
}

var errBody = errors.New("请求体格式错误")

func decodeBody(r *http.Request, in proto.Message) error {
	data, err := io.ReadAll(r.Body)
	if err != nil || protojson.Unmarshal(data, in) != nil {
		return errBody
	}
	return nil
}

func (e events) report(ctx context.Context, r *http.Request) (any, error) {
	var in pb.ReportEventRequest
	if err := decodeBody(r, &in); err != nil {
		return nil, err
	}
	// 只返回队列确认，不等待事件落库。
	return e.client.ReportEvent(ctx, &in)
}

func (e events) result(ctx context.Context, r *http.Request) (any, error) {
	var in pb.EventResult
	if err := decodeBody(r, &in); err != nil {
		return nil, err
	}
	_, err := e.client.ReportResult(ctx, &in)
	return nil, err
}

func (e events) get(ctx context.Context, r *http.Request) (any, error) {
	out, err := e.client.GetEvent(ctx, &pb.EventRequest{EventId: pathvar.Vars(r)["event_id"]})
	if err != nil {
		return nil, err
	}
	return detail(out), nil
}

func (e events) list(ctx context.Context, r *http.Request) (any, error) {
	in, err := listRequest(r.URL.RawQuery)
	if err != nil {
		return nil, err
	}
	out, err := e.client.ListEvents(ctx, in)
	if err != nil {
		return nil, err
	}
	items := make([]eventDetail, len(out.Items))
	for i, item := range out.Items {
		items[i] = detail(item)
	}
	return map[string]any{"items": items, "total": out.Total}, nil
}

func listRequest(raw string) (*pb.ListEventsRequest, error) {
	invalid := status.Error(codes.InvalidArgument, "查询参数无效")
	values, err := url.ParseQuery(raw)
	if err != nil {
		return nil, invalid
	}
	in := &pb.ListEventsRequest{}
	for key, entries := range values {
		if len(entries) != 1 {
			return nil, invalid
		}
		value := entries[0]
		switch key {
		case "service_id":
			in.ServiceId = &value
		case "delivery_status":
			in.DeliveryStatus = &value
		case "status":
			in.Status = &value
		case "page", "page_size":
			n, err := strconv.ParseInt(value, 10, 32)
			if err != nil || n < 1 {
				return nil, invalid
			}
			if key == "page" {
				in.Page = int32(n)
			} else {
				in.PageSize = int32(n)
			}
		default:
			return nil, invalid
		}
	}
	return in, nil
}
