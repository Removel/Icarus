package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	pb "github.com/Removel/Icarus/apps/backend/services/event/rpc/eventpb"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/server"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestReportEvent(t *testing.T) {
	c, stream, _ := fixture(t)
	s := server.NewEventServer(c)
	for i, tc := range []struct{ key, identity string }{{"sk_test", "service"}, {"uk_test", "user"}} {
		in := &pb.ReportEventRequest{Sender: "传感器", Content: "设备异常", Metadata: map[string]string{"room": "A"}}
		if i == 1 {
			in.Priority = "urgent"
			in.OccurredAt = new("2026-12-17T10:00:00Z")
			in.UserId = new("alice")
		}
		out, err := s.ReportEvent(reportContext(t, tc.key), in)
		if err != nil || uuid.Validate(out.GetEventId()) != nil {
			t.Fatalf("上报未返回事件 ID：%v", err)
		}
		raw, err := stream.GetMsg(t.Context(), uint64(i+1))
		if err != nil {
			t.Fatal(err)
		}
		var event pb.IncomingEvent
		if err := json.Unmarshal(raw.Data, &event); err != nil {
			t.Fatal(err)
		}
		if raw.Header.Get("Nats-Msg-Id") != out.EventId || event.EventId != out.EventId || event.ServiceId != sourceID || event.Source != "sensor" || event.IdentityType != tc.identity || event.Metadata["room"] != "A" || event.Content != in.Content {
			t.Fatal("队列中事件内容或来源不正确")
		}
		if _, err := time.Parse(time.RFC3339Nano, event.OccurredAt); err != nil {
			t.Fatal(err)
		}
		if i == 0 && event.Priority != "normal" || i == 1 && (event.Priority != "urgent" || event.GetUserId() != "alice" || event.OccurredAt != *in.OccurredAt) {
			t.Fatal("默认值或可选字段不正确")
		}
	}
	if _, total, err := c.Events.List(t.Context(), &pb.ListEventsRequest{}); err != nil || total != 0 {
		t.Fatal("生产者不应直接入库")
	}
	c.Queue.Close()
	if out, err := s.ReportEvent(reportContext(t, "uk_test"), &pb.ReportEventRequest{Sender: "a", Content: "b"}); status.Code(err) != codes.Unavailable || out != nil {
		t.Fatal("没有发布确认不能返回成功")
	}
}

func TestRejectInvalidEvent(t *testing.T) {
	c, stream, _ := fixture(t)
	s := server.NewEventServer(c)
	for _, ctx := range []context.Context{t.Context(), reportContext(t, "ak_invalid")} {
		if _, err := s.ReportEvent(ctx, &pb.ReportEventRequest{Sender: "a", Content: "b"}); status.Code(err) != codes.Unauthenticated {
			t.Fatalf("无效身份：%v", err)
		}
	}
	for _, in := range []*pb.ReportEventRequest{
		{Sender: "a", Content: " "}, {Content: "b"}, {Sender: "a", Content: "b", Priority: "high"},
		{Sender: "a", Content: "b", OccurredAt: new("yesterday")}, {Sender: "a", Content: "b", UserId: new(" ")},
		{Sender: "a", Content: "b", Metadata: map[string]string{"x": "\x00"}},
	} {
		if _, err := s.ReportEvent(reportContext(t, "sk_test"), in); status.Code(err) != codes.InvalidArgument {
			t.Fatalf("非法事件不应入队：%v", err)
		}
	}
	if info, err := stream.Info(t.Context()); err != nil || info.State.Msgs != 0 {
		t.Fatal("非法上报产生了队列消息")
	}
}
