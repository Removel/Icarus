package main

import (
	"context"
	"testing"

	pb "github.com/Removel/Icarus/apps/backend/services/event/rpc/eventpb"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s eventRPC) GetEvent(ctx context.Context, in *pb.EventRequest) (*pb.EventDetail, error) {
	s.checkAuth(ctx, "uk_source")
	if in.EventId != eventID {
		return nil, status.Error(codes.NotFound, "private details")
	}
	return &pb.EventDetail{Event: &pb.IncomingEvent{EventId: eventID, Source: "sensor"}, DeliveryStatus: "pending"}, nil
}

func (s eventRPC) ListEvents(ctx context.Context, in *pb.ListEventsRequest) (*pb.EventList, error) {
	s.checkAuth(ctx, "uk_source")
	if in.Page == 0 && in.PageSize == 0 && in.ServiceId == nil && in.Status == nil && in.DeliveryStatus == nil {
		return &pb.EventList{}, nil
	}
	if in.Page != 2 || in.PageSize != 10 || in.GetServiceId() != sourceID || in.GetStatus() != "completed" || in.GetDeliveryStatus() != "delivered" {
		s.t.Error("分页及过滤参数传递错误")
	}
	return &pb.EventList{Total: 11, Items: []*pb.EventDetail{{
		Event:          &pb.IncomingEvent{EventId: eventID, Metadata: map[string]string{"room": "A"}},
		Result:         &pb.EventResult{EventId: eventID, Status: "completed", Outcome: new("replied"), DraftReply: new("已回复")},
		DeliveryStatus: "delivered", TargetServiceId: new(sourceID), CompletedAt: new("2026-12-17T10:01:00Z"),
	}}}, nil
}

func TestEventQueryHTTP(t *testing.T) {
	h := routes(t)
	item := request(t, h, "GET", "/events/"+eventID, "", 0, "uk_source").(map[string]any)
	for _, name := range []string{"result", "target_service_id", "delivered_at", "completed_at"} {
		if value, ok := item[name]; !ok || value != nil {
			t.Fatalf("%s 应显式返回 null", name)
		}
	}
	event := item["event"].(map[string]any)
	if event["event_id"] != eventID || item["delivery_status"] != "pending" || event["metadata"] == nil {
		t.Fatal("详情响应缺少原始事件信息")
	}
	empty := request(t, h, "GET", "/events", "", 0, "uk_source").(map[string]any)
	if items, ok := empty["items"].([]any); !ok || len(items) != 0 || empty["total"] != float64(0) {
		t.Fatal("空分页应返回空数组和数字 0")
	}
	list := request(t, h, "GET", "/events?page=2&page_size=10&service_id="+sourceID+"&delivery_status=delivered&status=completed", "", 0, "uk_source").(map[string]any)
	got := list["items"].([]any)[0].(map[string]any)
	if list["total"] != float64(11) || got["result"].(map[string]any)["draft_reply"] != "已回复" || got["event"].(map[string]any)["metadata"].(map[string]any)["room"] != "A" || got["completed_at"] == nil {
		t.Fatal("结果或分页总数错误")
	}
}
