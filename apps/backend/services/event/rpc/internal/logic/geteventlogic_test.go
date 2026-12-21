package logic_test

import (
	"testing"

	pb "github.com/Removel/Icarus/apps/backend/services/event/rpc/eventpb"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/server"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/testutil"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestChatRecordsAreSourceScopedAndContainNoMessage(t *testing.T) {
	c, _, _ := testutil.Fixture(t)
	s := server.NewEventServer(c)
	web, other := testutil.ReportContext(t, "uk_webui"), testutil.ReportContext(t, "uk_test")
	chat := testutil.ChatRequest()
	chat.Metadata = map[string]string{"note": "private"}
	chat.Resources = []*pb.ResourceRef{{ResourceId: "webui/private.png"}}
	chat.RequestOptions = &pb.RequestOptions{WebSearch: new(true)}
	out, err := s.ReportEvent(web, chat)
	if err != nil {
		t.Fatal(err)
	}
	id := out.EventId
	req := &pb.EventRequest{EventId: id}
	if _, err := s.GetEvent(other, req); status.Code(err) != codes.NotFound {
		t.Fatal("其他来源不应能查询聊天事件")
	}
	if list, err := s.ListEvents(other, &pb.ListEventsRequest{}); err != nil || list.Total != 0 {
		t.Fatal("其他来源不应看到聊天事件计数")
	}
	row, err := c.Events.Get(t.Context(), id)
	if err != nil || row.Content != "" || len(row.Metadata) != 0 {
		t.Fatalf("存储只能保留聊天投递记录：%v", err)
	}
	if err := c.Events.SetTarget(t.Context(), id, testutil.AgentID); err != nil {
		t.Fatal(err)
	}
	result := &pb.EventResult{EventId: id, Status: "completed", Outcome: new("replied"), SessionId: chat.SessionId, TaskId: new("t1"), Summary: "private", DraftReply: new("private"), Error: new("private")}
	if _, err := s.ReportResult(testutil.ReportContext(t, "sk_agent"), result); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetEvent(web, req)
	if err != nil || got.Result.GetTaskId() != "t1" || got.Event.GetSessionId() != "mine" || got.Event.Kind != "chat" || got.Event.GetSubmissionId() != "submit-1" ||
		got.Event.Content != "" || len(got.Event.Resources) != 0 || got.Event.RequestOptions != nil || len(got.Event.Metadata) != 0 ||
		got.Result.Summary == "private" || got.Result.DraftReply != nil || got.Result.Error != nil {
		t.Fatalf("聊天详情只能展示关联与状态：%v", err)
	}
}

func TestEventRPCPermissions(t *testing.T) {
	c, _, _ := testutil.Fixture(t)
	s := server.NewEventServer(c)
	id := testutil.StoreEvent(t, c.Events, testutil.SourceID).EventId
	req := &pb.EventRequest{EventId: id}
	result := &pb.EventResult{EventId: id, Status: "in_progress"}
	if _, err := s.GetEvent(t.Context(), req); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("未认证不得查询：%v", err)
	}
	service := testutil.ReportContext(t, "sk_test")
	if _, err := s.GetEvent(service, req); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("service_key 不得查询详情：%v", err)
	}
	if _, err := s.ListEvents(service, &pb.ListEventsRequest{}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("service_key 不得查询列表：%v", err)
	}
	agent := testutil.ReportContext(t, "sk_agent")
	if _, err := s.ReportResult(agent, result); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("未绑定目标不得回调：%v", err)
	}
	if err := c.Events.SetTarget(t.Context(), id, testutil.AgentID); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"uk_test", "sk_test"} {
		if _, err := s.ReportResult(testutil.ReportContext(t, key), result); status.Code(err) != codes.PermissionDenied {
			t.Fatalf("用户或其他服务不得替目标服务回调：%v", err)
		}
	}
	if row, err := c.Events.Get(t.Context(), id); err != nil || row.Status != nil {
		t.Fatal("无权回调不得改变事件状态")
	}
}
