package logic_test

import (
	"strings"
	"testing"

	pb "github.com/Removel/Icarus/apps/backend/services/event/rpc/eventpb"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/server"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/testutil"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestInvalidEventQueriesAndResults(t *testing.T) {
	c, _, _ := testutil.Fixture(t)
	s := server.NewEventServer(c)
	user, agent := testutil.ReportContext(t, "uk_test"), testutil.ReportContext(t, "sk_agent")
	for id, want := range map[string]codes.Code{"bad": codes.InvalidArgument, uuid.NewString(): codes.NotFound} {
		if _, err := s.GetEvent(user, &pb.EventRequest{EventId: id}); status.Code(err) != want {
			t.Fatalf("查询错误码：%v", err)
		}
		if _, err := s.ReportResult(agent, &pb.EventResult{EventId: id, Status: "blocked"}); status.Code(err) != want {
			t.Fatalf("回调错误码：%v", err)
		}
	}
	for _, req := range []*pb.ListEventsRequest{{Page: -1}, {PageSize: -1}, {PageSize: 101}, {ServiceId: new("invalid")}, {Status: new("failed")}, {DeliveryStatus: new("completed")}} {
		if _, err := s.ListEvents(user, req); status.Code(err) != codes.InvalidArgument {
			t.Fatalf("应拒绝无效筛选：%v", err)
		}
	}
	id := testutil.StoreEvent(t, c.Events, testutil.SourceID).EventId
	if err := c.Events.SetTarget(t.Context(), id, testutil.AgentID); err != nil {
		t.Fatal(err)
	}
	for _, result := range []*pb.EventResult{
		{Status: "invalid"}, {Status: "completed"}, {Status: "completed", Outcome: new("unknown")},
		{Status: "in_progress", Outcome: new("failed")}, {Status: "blocked", Outcome: new("ignored")},
		{Status: "waiting_approval", Outcome: new("replied")},
		{Status: "waiting_approval", Outcome: new("needs_user"), ApprovalRequest: &pb.ApprovalRequest{RequestId: "req", EventId: uuid.NewString()}},
		{Status: "in_progress", TaskId: new(strings.Repeat("x", 129))},
	} {
		result.EventId = id
		if _, err := s.ReportResult(agent, result); status.Code(err) != codes.InvalidArgument {
			t.Fatalf("应拒绝无效处理结果：%v", err)
		}
	}
	if row, err := c.Events.Get(t.Context(), id); err != nil || row.Status != nil {
		t.Fatal("非法回调不应入库")
	}
}
