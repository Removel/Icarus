package main

import (
	"testing"

	pb "github.com/Removel/Icarus/apps/backend/services/event/rpc/eventpb"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/server"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestEventRPCPermissions(t *testing.T) {
	c, _, _ := fixture(t)
	s := server.NewEventServer(c)
	id := storeEvent(t, c.Events, sourceID).EventId
	req := &pb.EventRequest{EventId: id}
	result := &pb.EventResult{EventId: id, Status: "in_progress"}
	if _, err := s.GetEvent(t.Context(), req); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("未认证不得查询：%v", err)
	}
	service := reportContext(t, "sk_test")
	if _, err := s.GetEvent(service, req); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("service_key 不得查询详情：%v", err)
	}
	if _, err := s.ListEvents(service, &pb.ListEventsRequest{}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("service_key 不得查询列表：%v", err)
	}
	agent := reportContext(t, "sk_agent")
	if _, err := s.ReportResult(agent, result); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("未绑定目标不得回调：%v", err)
	}
	if err := c.Events.SetTarget(t.Context(), id, agentID); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"uk_test", "sk_test"} {
		if _, err := s.ReportResult(reportContext(t, key), result); status.Code(err) != codes.PermissionDenied {
			t.Fatalf("用户或其他服务不得替目标服务回调：%v", err)
		}
	}
	if row, err := c.Events.Get(t.Context(), id); err != nil || row.Status != nil {
		t.Fatal("无权回调不得改变事件状态")
	}
}
