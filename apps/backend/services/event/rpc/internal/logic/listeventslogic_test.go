package logic_test

import (
	"testing"

	pb "github.com/Removel/Icarus/apps/backend/services/event/rpc/eventpb"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/server"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/testutil"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
)

func TestEventListFilters(t *testing.T) {
	c, _, _ := testutil.Fixture(t)
	s := server.NewEventServer(c)
	user := testutil.ReportContext(t, "uk_test")
	other := uuid.NewString()
	for range 20 {
		testutil.StoreEvent(t, c.Events, testutil.SourceID)
	}
	in := testutil.StoreEvent(t, c.Events, other)
	if err := c.Events.SetTarget(t.Context(), in.EventId, testutil.AgentID); err != nil {
		t.Fatal(err)
	}
	if err := c.Events.MarkDelivered(t.Context(), in.EventId); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReportResult(testutil.ReportContext(t, "sk_agent"), &pb.EventResult{EventId: in.EventId, Status: "completed", Outcome: new("failed"), Error: new("超时")}); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListEvents(user, &pb.ListEventsRequest{})
	if err != nil || list.Total != 21 || len(list.Items) != 20 {
		t.Fatalf("默认分页错误：%v", err)
	}
	page, err := s.ListEvents(user, &pb.ListEventsRequest{Page: 2})
	if err != nil || page.Total != 21 || len(page.Items) != 1 {
		t.Fatalf("第二页错误：%v", err)
	}
	detail, err := s.GetEvent(user, &pb.EventRequest{EventId: in.EventId})
	if err != nil {
		t.Fatal(err)
	}
	filter := &pb.ListEventsRequest{ServiceId: &other, DeliveryStatus: new("delivered"), Status: new("completed"), PageSize: 100}
	list, err = s.ListEvents(user, filter)
	if err != nil || list.Total != 1 || len(list.Items) != 1 || !proto.Equal(list.Items[0], detail) {
		t.Fatalf("跨服务筛选与详情不一致：%v", err)
	}
	filter.Status = new("blocked")
	if list, err = s.ListEvents(user, filter); err != nil || list.Total != 0 || len(list.Items) != 0 {
		t.Fatal("筛选应为交集")
	}
}
