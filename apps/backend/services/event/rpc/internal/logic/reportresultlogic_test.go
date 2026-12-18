package logic_test

import (
	"testing"
	"time"

	pb "github.com/Removel/Icarus/apps/backend/services/event/rpc/eventpb"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/server"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/testutil"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
)

func TestChatCallbackCannotSwitchTask(t *testing.T) {
	c, _, _ := testutil.Fixture(t)
	s := server.NewEventServer(c)
	request := testutil.ChatRequest()
	out, err := s.ReportEvent(testutil.ReportContext(t, "uk_webui"), request)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Events.SetTarget(t.Context(), out.EventId, testutil.AgentID); err != nil {
		t.Fatal(err)
	}
	agent := testutil.ReportContext(t, "sk_agent")
	update := &pb.EventResult{EventId: out.EventId, SessionId: request.SessionId, TaskId: new("task"), Status: "in_progress"}
	if _, err := s.ReportResult(agent, update); err != nil {
		t.Fatal(err)
	}
	update.TaskId, update.Status, update.Outcome = new("other"), "completed", new("replied")
	if _, err := s.ReportResult(agent, update); err == nil {
		t.Fatal("已关联的聊天任务不能被另一任务的终态覆盖")
	}
	update.TaskId, update.Outcome, update.Error = new("task"), new("failed"), new("cancelled")
	if _, err := s.ReportResult(agent, update); err != nil {
		t.Fatal(err)
	}
	row, err := c.Events.Get(t.Context(), out.EventId)
	if err != nil || row.Result().GetTaskId() != "task" || row.Result().GetError() != "cancelled" || row.Result().GetOutcome() != "failed" {
		t.Fatal("取消回报应保留任务和取消状态，不保存自由格式的错误信息")
	}
}

func TestEventResultBeforeDeliveryAck(t *testing.T) {
	c, _, _ := testutil.Fixture(t)
	s := server.NewEventServer(c)
	in := testutil.StoreEvent(t, c.Events, uuid.NewString())
	user, agent := testutil.ReportContext(t, "uk_test"), testutil.ReportContext(t, "sk_agent")
	get := func() *pb.EventDetail {
		t.Helper()
		out, err := s.GetEvent(user, &pb.EventRequest{EventId: in.EventId})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	before := get()
	if !proto.Equal(before.Event, in) || before.Result != nil || before.TargetServiceId != nil || before.DeliveryStatus != "pending" || before.DeliveredAt != nil || before.CompletedAt != nil {
		t.Fatal("跨来源查询应保留完整事件，未回调时不应构造结果")
	}
	if err := c.Events.SetTarget(t.Context(), in.EventId, testutil.AgentID); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"blocked", "in_progress"} {
		result := &pb.EventResult{EventId: in.EventId, Status: state, Summary: "处理中"}
		if _, err := s.ReportResult(agent, result); err != nil {
			t.Fatal(err)
		}
		if got := get(); !proto.Equal(got.Result, result) || got.CompletedAt != nil {
			t.Fatal("中间状态错误")
		}
	}
	waiting := &pb.EventResult{EventId: in.EventId, Status: "waiting_approval", Outcome: new("needs_user"), Summary: "等待确认",
		ApprovalRequest: &pb.ApprovalRequest{RequestId: "req1", EventId: in.EventId, Action: "send_reply", Summary: "发送回复"}}
	if _, err := s.ReportResult(agent, waiting); err != nil {
		t.Fatal(err)
	}
	if got := get(); !proto.Equal(got.Result, waiting) || got.CompletedAt != nil {
		t.Fatal("审批请求未完整保留")
	}
	final := &pb.EventResult{EventId: in.EventId, Status: "completed", Outcome: new("replied"), Summary: "已回复",
		ChannelId: new("channel"), SessionId: new("session"), TaskId: new("task"), DraftReply: new("日程已查到")}
	if _, err := s.ReportResult(agent, final); err != nil {
		t.Fatal(err)
	}
	early := get()
	if !proto.Equal(early.Result, final) || early.GetTargetServiceId() != testutil.AgentID || early.CompletedAt == nil || early.DeliveredAt != nil || early.DeliveryStatus != "pending" {
		t.Fatal("提前到达的终态回调不应替代投递确认")
	}
	if err := c.Events.MarkDelivered(t.Context(), in.EventId); err != nil {
		t.Fatal(err)
	}
	delivered := get()
	for _, ts := range []string{delivered.CreatedAt, delivered.UpdatedAt, delivered.GetDeliveredAt(), delivered.GetCompletedAt()} {
		if _, err := time.Parse(time.RFC3339Nano, ts); err != nil {
			t.Fatal(err)
		}
	}
	for _, retry := range []*pb.EventResult{final, waiting} {
		if _, err := s.ReportResult(agent, retry); err != nil {
			t.Fatal(err)
		}
	}
	if !proto.Equal(get(), delivered) || !proto.Equal(delivered.Event, in) || !proto.Equal(delivered.Result, final) || delivered.DeliveryStatus != "delivered" {
		t.Fatal("重复或晚到的回调不应覆盖终态及投递信息")
	}
}
