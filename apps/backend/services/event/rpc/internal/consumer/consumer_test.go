package consumer_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/Removel/Icarus/apps/backend/services/event/rpc/eventpb"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/consumer"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/server"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/testutil"

	"github.com/nats-io/nats.go/jetstream"
	"gorm.io/gorm"
)

func waitFor(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatal("等待事件处理超时")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func startConsumer(t *testing.T, c *svc.ServiceContext) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); consumer.Run(ctx, c) }()
	t.Cleanup(func() { cancel(); <-done })
}

func waitEmpty(t *testing.T, stream jetstream.Stream) {
	t.Helper()
	waitFor(t, func() bool { info, err := stream.Info(t.Context()); return err == nil && info.State.Msgs == 0 })
}

func TestUrgentChatPassesBlockedObservationAndWaitsForSession(t *testing.T) {
	c, stream, _ := testutil.Fixture(t)
	s := server.NewEventServer(c)
	blocked, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var event pb.IncomingEvent
		if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
			t.Error(err)
			return
		}
		if event.Kind != "chat" {
			close(blocked)
			<-release
		} else {
			if event.Content != "请分析这份代码" || event.Priority != "urgent" || event.GetSessionId() != "mine" {
				t.Error("聊天内容或目标未传递给 Agent")
			}
			// 首次只有内存登记，第二次模拟 Agent 重启后重新接收并落盘。
			if calls.Add(1) == 2 {
				_, err := s.ReportResult(testutil.ReportContext(t, "sk_agent"), &pb.EventResult{
					EventId: event.EventId, SessionId: event.SessionId, TaskId: new("real-task"), Status: "in_progress",
				})
				if err != nil {
					t.Error(err)
				}
			}
		}
		fmt.Fprintf(w, `{"accepted":true,"event_id":%q}`, event.EventId)
	}))
	t.Cleanup(agent.Close)
	c.Services = testutil.Registry{URL: agent.URL, AllowUserControl: true}
	startConsumer(t, c)
	defer close(release)
	if _, err := s.ReportEvent(testutil.ReportContext(t, "sk_test"), &pb.ReportEventRequest{Sender: "sensor", Content: "notice"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-blocked:
	case <-time.After(3 * time.Second):
		t.Fatal("普通投递未开始")
	}
	out, err := s.ReportEvent(testutil.ReportContext(t, "uk_webui"), testutil.ChatRequest())
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		info, err := stream.Info(t.Context())
		return err == nil && info.State.Msgs == 1
	})
	row, err := c.Events.Get(t.Context(), out.EventId)
	if err != nil || calls.Load() != 2 || row.Content != "" || row.DeliveryStatus != model.DeliveryDelivered || row.Result().GetTaskId() != "real-task" {
		t.Fatalf("聊天需独立投递并等到会话确认：%v；调用 %d 次", err, calls.Load())
	}
}

func TestChatCannotUseObservationOnlyTarget(t *testing.T) {
	c, stream, _ := testutil.Fixture(t)
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("用户控制关闭时不能投递聊天") }))
	t.Cleanup(agent.Close)
	c.Services = testutil.Registry{URL: agent.URL}
	out, err := server.NewEventServer(c).ReportEvent(testutil.ReportContext(t, "uk_webui"), testutil.ChatRequest())
	if err != nil {
		t.Fatal(err)
	}
	startConsumer(t, c)
	waitEmpty(t, stream)
	row, err := c.Events.Get(t.Context(), out.EventId)
	if err != nil || row.DeliveryStatus != model.DeliveryFailed || row.Content != "" {
		t.Fatal("未授权投递应留下无正文的失败记录")
	}
}

func TestDispatch(t *testing.T) {
	c, stream, _ := testutil.Fixture(t)
	var calls atomic.Int32
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var event pb.IncomingEvent
		if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
			t.Error(err)
			return
		}
		row, err := c.Events.Get(r.Context(), event.EventId)
		if err != nil || row.TargetServiceID == nil || *row.TargetServiceID != testutil.AgentID || row.DeliveryStatus != model.DeliveryPending {
			t.Error("必须先入库并绑定目标再发起 HTTP 请求")
			return
		}
		if r.Method != "POST" || r.URL.Path != "/base/events" || r.Header.Get("Authorization") != "" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("Agent 投递协议错误")
		}
		switch calls.Add(1) {
		case 1:
			fmt.Fprint(w, `{"accepted":true,"event_id":"wrong"}`)
		case 2:
			fmt.Fprintf(w, `{"accepted":false,"event_id":%q}`, event.EventId)
		default:
			fmt.Fprintf(w, `{"accepted":true,"event_id":%q}`, event.EventId)
		}
	}))
	t.Cleanup(agent.Close)
	c.Services = testutil.Registry{URL: agent.URL + "/base/"}
	out, err := server.NewEventServer(c).ReportEvent(testutil.ReportContext(t, "sk_test"), &pb.ReportEventRequest{Sender: "a", Content: "b"})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := stream.GetMsg(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	startConsumer(t, c)
	waitEmpty(t, stream)
	row, err := c.Events.Get(t.Context(), out.EventId)
	if err != nil || calls.Load() != 3 || row.DeliveryStatus != model.DeliveryDelivered || row.DeliveredAt == nil || row.Status != nil {
		t.Fatalf("确认重试或投递状态错误：%v，调用 %d 次", err, calls.Load())
	}
	if _, err := c.Queue.Publish(t.Context(), raw.Subject, "duplicate", raw.Data); err != nil {
		t.Fatal(err)
	}
	waitEmpty(t, stream)
	if calls.Load() != 3 {
		t.Fatal("已投递事件被重复发送")
	}
}

func TestDispatchWaitsForDatabaseBeforeAck(t *testing.T) {
	c, stream, db := testutil.Fixture(t)
	var calls, failedUpdates atomic.Int32
	var unavailable atomic.Bool
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var event pb.IncomingEvent
		if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
			t.Error(err)
			return
		}
		calls.Add(1)
		unavailable.Store(true)
		fmt.Fprintf(w, `{"accepted":true,"event_id":%q}`, event.EventId)
	}))
	t.Cleanup(agent.Close)
	c.Services = testutil.Registry{URL: agent.URL}
	if err := db.Callback().Update().Before("gorm:update").Register("test:storage_unavailable", func(tx *gorm.DB) {
		if unavailable.Load() {
			failedUpdates.Add(1)
			tx.AddError(fmt.Errorf("模拟数据库写入失败"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	out, err := server.NewEventServer(c).ReportEvent(testutil.ReportContext(t, "uk_test"), &pb.ReportEventRequest{Sender: "a", Content: "b"})
	if err != nil {
		t.Fatal(err)
	}
	startConsumer(t, c)
	waitFor(t, func() bool { return failedUpdates.Load() >= 2 })
	if info, err := stream.Info(t.Context()); err != nil || info.State.Msgs != 1 {
		t.Fatal("数据库未写入确认前不能 ACK")
	}
	unavailable.Store(false)
	waitEmpty(t, stream)
	row, err := c.Events.Get(t.Context(), out.EventId)
	if err != nil || row.DeliveryStatus != model.DeliveryDelivered || calls.Load() != 1 {
		t.Fatalf("数据库恢复后应保存投递结果而不重复发送：%v，调用 %d 次", err, calls.Load())
	}
}

func TestDispatchExhaustion(t *testing.T) {
	c, stream, _ := testutil.Fixture(t)
	if _, err := c.Queue.Publish(t.Context(), "icarus.event.incoming", "invalid", []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	out, err := server.NewEventServer(c).ReportEvent(testutil.ReportContext(t, "uk_test"), &pb.ReportEventRequest{Sender: "a", Content: "b"})
	if err != nil {
		t.Fatal(err)
	}
	startConsumer(t, c)
	waitEmpty(t, stream)
	rows, total, err := c.Events.List(t.Context(), &pb.ListEventsRequest{}, testutil.SourceID)
	if err != nil || total != 1 || rows[0].EventID != out.EventId || rows[0].DeliveryStatus != model.DeliveryFailed || rows[0].DeliveredAt != nil {
		t.Fatalf("离线重试耗尽后应只留下失败记录：%v", err)
	}
}
