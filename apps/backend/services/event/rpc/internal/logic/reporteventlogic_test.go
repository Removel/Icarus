package logic_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	pb "github.com/Removel/Icarus/apps/backend/services/event/rpc/eventpb"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/server"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/testutil"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestReportEvent(t *testing.T) {
	c, stream, _ := testutil.Fixture(t)
	s := server.NewEventServer(c)
	for i, tc := range []struct{ key, identity string }{{"sk_test", "service"}, {"uk_test", "user"}} {
		in := &pb.ReportEventRequest{Sender: "传感器", Content: "设备异常", Metadata: map[string]string{"room": "A"}}
		if i == 1 {
			in.Priority = "urgent"
			in.OccurredAt = new("2026-12-17T10:00:00Z")
			in.UserId = new("alice")
		}
		out, err := s.ReportEvent(testutil.ReportContext(t, tc.key), in)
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
		if raw.Header.Get("Nats-Msg-Id") != out.EventId || event.EventId != out.EventId || event.ServiceId != testutil.SourceID || event.Source != "sensor" || event.IdentityType != tc.identity || event.Metadata["room"] != "A" || event.Content != in.Content {
			t.Fatal("队列中事件内容或来源不正确")
		}
		if _, err := time.Parse(time.RFC3339Nano, event.OccurredAt); err != nil {
			t.Fatal(err)
		}
		if i == 0 && event.Priority != "normal" || i == 1 && (event.Priority != "urgent" || event.GetUserId() != "alice" || event.OccurredAt != *in.OccurredAt) {
			t.Fatal("默认值或可选字段不正确")
		}
	}
	if _, total, err := c.Events.List(t.Context(), &pb.ListEventsRequest{}, testutil.SourceID); err != nil || total != 0 {
		t.Fatal("生产者不应直接入库")
	}
	c.Queue.Close()
	if out, err := s.ReportEvent(testutil.ReportContext(t, "uk_test"), &pb.ReportEventRequest{Sender: "a", Content: "b"}); status.Code(err) != codes.Unavailable || out != nil {
		t.Fatal("没有发布确认不能返回成功")
	}
}

func TestChatEnvelope(t *testing.T) {
	c, stream, _ := testutil.Fixture(t)
	s := server.NewEventServer(c)
	user := testutil.ReportContext(t, "uk_webui")
	in := testutil.ChatRequest()
	for _, key := range []string{"sk_test", "uk_test"} {
		if _, err := s.ReportEvent(testutil.ReportContext(t, key), in); status.Code(err) != codes.PermissionDenied {
			t.Fatalf("聊天来源必须是已授权的 WebUI 用户：%v", err)
		}
	}
	for _, bad := range []*pb.ReportEventRequest{
		{Sender: "sensor", Content: "notice", SessionId: new("mine")},
		{Kind: "chat", Content: "no target", Sender: "webui"},
	} {
		if _, err := s.ReportEvent(user, bad); status.Code(err) != codes.InvalidArgument {
			t.Fatalf("不应接收不完整或冒用聊天字段的事件：%v", err)
		}
	}
	in.Content = ""
	in.Resources = []*pb.ResourceRef{{ResourceId: "../secret.png"}}
	if _, err := s.ReportEvent(user, in); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("不应转发非法资源引用：%v", err)
	}
	in.Resources[0].ResourceId = "webui/input.png"
	in.RequestOptions = &pb.RequestOptions{WebSearch: new(false)}
	if _, err := s.ReportEvent(user, in); err != nil {
		t.Fatal(err)
	}
	raw, err := stream.GetMsg(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	var event pb.IncomingEvent
	if err := json.Unmarshal(raw.Data, &event); err != nil || event.Kind != "chat" || event.Priority != "urgent" ||
		event.Source != "webui" || event.IdentityType != "user" || event.GetSessionId() != "mine" ||
		event.GetSubmissionId() != "submit-1" || len(event.Resources) != 1 || event.Resources[0].ResourceId != "webui/input.png" ||
		event.RequestOptions == nil || event.RequestOptions.WebSearch == nil || event.RequestOptions.DeepSearch != nil {
		t.Fatalf("聊天投递应保留图片和选项的字段存在性：%v", err)
	}
}

func TestChatSubmissionIdempotency(t *testing.T) {
	c, stream, _ := testutil.Fixture(t)
	s := server.NewEventServer(c)
	user := testutil.ReportContext(t, "uk_webui")
	ids := make(chan string, 5)
	for range cap(ids) {
		go func() {
			out, err := s.ReportEvent(user, testutil.ChatRequest())
			if err != nil {
				t.Error(err)
			}
			ids <- out.GetEventId()
		}()
	}
	id := <-ids
	for i := 1; i < cap(ids); i++ {
		if got := <-ids; got != id {
			t.Errorf("同一提交得到不同事件：%s、%s", id, got)
		}
	}
	if info, err := stream.Info(t.Context()); err != nil || info.State.Msgs != 1 {
		t.Fatal("并发重试应只入队一次")
	}
	changed := testutil.ChatRequest()
	changed.Content = "另外一个请求"
	if _, err := s.ReportEvent(user, changed); status.Code(err) != codes.AlreadyExists {
		t.Fatalf("相同提交标识不能覆盖原请求：%v", err)
	}
	changed.SessionId = new("another-session")
	if out, err := s.ReportEvent(user, changed); err != nil || out.EventId == id {
		t.Fatalf("不同会话的提交标识互不影响：%v", err)
	}
}

func TestRetryChatAfterPublishFailure(t *testing.T) {
	c, _, _ := testutil.Fixture(t)
	s := server.NewEventServer(c)
	user := testutil.ReportContext(t, "uk_webui")
	queue := c.QueueConfig.Subject
	c.QueueConfig.Subject = "unconfigured"
	in := testutil.ChatRequest()
	in.Priority = "normal"
	if _, err := s.ReportEvent(user, in); status.Code(err) != codes.Unavailable {
		t.Fatal("未入队不得确认")
	}
	list, err := s.ListEvents(user, &pb.ListEventsRequest{})
	if err != nil || list.Total != 1 {
		t.Fatalf("应保留无正文的待投递记录：%v", err)
	}
	c.QueueConfig.Subject = queue
	out, err := s.ReportEvent(user, in)
	if err != nil || out.EventId != list.Items[0].Event.EventId {
		t.Fatalf("补投必须复用原事件：%v", err)
	}
}

func TestRejectInvalidEvent(t *testing.T) {
	c, stream, _ := testutil.Fixture(t)
	s := server.NewEventServer(c)
	for _, ctx := range []context.Context{t.Context(), testutil.ReportContext(t, "ak_invalid")} {
		if _, err := s.ReportEvent(ctx, &pb.ReportEventRequest{Sender: "a", Content: "b"}); status.Code(err) != codes.Unauthenticated {
			t.Fatalf("无效身份：%v", err)
		}
	}
	for _, in := range []*pb.ReportEventRequest{
		{Sender: "a", Content: " "}, {Content: "b"}, {Sender: "a", Content: "b", Priority: "high"},
		{Sender: "a", Content: "b", OccurredAt: new("yesterday")}, {Sender: "a", Content: "b", UserId: new(" ")},
		{Sender: "a", Content: "b", Metadata: map[string]string{"x": "\x00"}},
	} {
		if _, err := s.ReportEvent(testutil.ReportContext(t, "sk_test"), in); status.Code(err) != codes.InvalidArgument {
			t.Fatalf("非法事件不应入队：%v", err)
		}
	}
	if info, err := stream.Info(t.Context()); err != nil || info.State.Msgs != 0 {
		t.Fatal("非法上报产生了队列消息")
	}
}
