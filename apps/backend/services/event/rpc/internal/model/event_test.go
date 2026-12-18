package model

import (
	"errors"
	"testing"
	"time"

	pb "github.com/Removel/Icarus/apps/backend/services/event/rpc/eventpb"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { pool.Close() })
	if err := db.AutoMigrate(&Event{}); err != nil {
		t.Fatal(err)
	}
	return NewStore(db)
}

func incoming() *pb.IncomingEvent {
	return &pb.IncomingEvent{
		EventId: uuid.NewString(), ServiceId: uuid.NewString(), Source: "webui", IdentityType: "user",
		Content: "查询待办", Sender: "用户", UserId: new("user-1"), Metadata: map[string]string{"topic": "日程"},
		OccurredAt: "2026-12-17T10:00:00+08:00",
	}
}

func insert(t *testing.T, store *Store, in *pb.IncomingEvent) {
	t.Helper()
	if created, err := store.Create(t.Context(), in); err != nil || !created {
		t.Fatalf("首次入库失败：%v", err)
	}
}

func load(t *testing.T, store *Store, id string) *Event {
	t.Helper()
	row, err := store.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return row
}

func TestCreatePreservesFirstEvent(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	in := incoming()
	insert(t, s, in)
	row := load(t, s, in.EventId)
	if row.Priority != "normal" || row.DeliveryStatus != "pending" || row.Status != nil || row.TargetServiceID != nil || row.Outcome != nil || row.DeliveredAt != nil || row.CompletedAt != nil {
		t.Fatal("事件应从待投递、无处理结果开始")
	}
	if row.CreatedAt.IsZero() || row.UpdatedAt.IsZero() || !row.OccurredAt.Equal(time.Date(2026, 12, 17, 2, 0, 0, 0, time.UTC)) {
		t.Fatal("发生时间和入库时间应独立保存")
	}
	if err := s.MarkDeliveryFailed(ctx, in.EventId); err != nil {
		t.Fatal(err)
	}
	duplicate := incoming()
	duplicate.EventId, duplicate.Content, duplicate.Source = in.EventId, "重复消息", "other"
	duplicate.Metadata = nil
	if created, err := s.Create(ctx, duplicate); err != nil || created {
		t.Fatalf("重复消息应跳过：%v", err)
	}
	got := load(t, s, in.EventId)
	if got.DeliveryStatus != "failed" || got.Content != in.Content || got.Source != in.Source || got.ServiceID != in.ServiceId || got.Metadata["topic"] != "日程" || got.UserID == nil || *got.UserID != "user-1" {
		t.Fatal("重复入库覆盖了原事件或投递状态")
	}
}

func TestEarlyResultAndDeliveryRetry(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	in := incoming()
	insert(t, s, in)
	id, agent := in.EventId, uuid.NewString()
	for range 2 {
		if err := s.SetTarget(ctx, id, agent); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetTarget(ctx, id, uuid.NewString()); !errors.Is(err, ErrTargetConflict) {
		t.Fatalf("重复消费不能替换已绑定的回调目标：%v", err)
	}
	result := &pb.EventResult{EventId: id, Status: "completed", Outcome: new("replied"), Summary: "完成", DraftReply: new("回复"),
		ChannelId: new("channel"), SessionId: new("session"), TaskId: new("task")}
	if err := s.UpdateResult(ctx, result); err != nil {
		t.Fatal(err)
	}
	early := load(t, s, id)
	if early.TargetServiceID == nil || *early.TargetServiceID != agent || early.CompletedAt == nil || early.DeliveryStatus != "pending" || early.DeliveredAt != nil {
		t.Fatal("提前回调不应替代投递确认")
	}
	if err := s.MarkDelivered(ctx, id); err != nil {
		t.Fatal(err)
	}
	first := load(t, s, id)
	if first.DeliveredAt == nil || first.DeliveryStatus != "delivered" {
		t.Fatal("投递成功应记录首次确认时间")
	}
	if err := s.MarkDelivered(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkDeliveryFailed(ctx, id); err != nil {
		t.Fatal(err)
	}
	for _, retry := range []*pb.EventResult{result, {EventId: id, Status: "in_progress", Summary: "迟到的回调"}} {
		if err := s.UpdateResult(ctx, retry); err != nil {
			t.Fatal(err)
		}
	}
	got := load(t, s, id)
	if got.DeliveryStatus != "delivered" || !got.DeliveredAt.Equal(*first.DeliveredAt) || !got.CompletedAt.Equal(*early.CompletedAt) || !got.UpdatedAt.Equal(first.UpdatedAt) {
		t.Fatal("重复确认或过期回调改变了已记录的终态或时间")
	}
	if *got.Status != "completed" || *got.Outcome != "replied" || *got.Summary != "完成" || *got.DraftReply != "回复" || *got.ChannelID != "channel" || *got.SessionID != "session" || *got.TaskID != "task" {
		t.Fatal("投递更新不应覆盖 Agent 的处理结果")
	}
}

func TestApprovalAndFinalResult(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	in := incoming()
	in.Metadata = nil
	insert(t, s, in)
	id := in.EventId
	if err := s.SetTarget(ctx, id, uuid.NewString()); err != nil {
		t.Fatal(err)
	}
	approval := &pb.ApprovalRequest{RequestId: "req-1", EventId: id, Action: "send_reply", Summary: "允许回复？"}
	waiting := &pb.EventResult{EventId: id, Status: "waiting_approval", Outcome: new("needs_user"), ApprovalRequest: approval, DraftReply: new("草稿")}
	if err := s.UpdateResult(ctx, waiting); err != nil {
		t.Fatal(err)
	}
	row := load(t, s, id)
	if !proto.Equal(row.ApprovalRequest, approval) || row.CompletedAt != nil || row.Metadata == nil {
		t.Fatal("审批信息、空元数据或完成时间不正确")
	}
	if err := s.UpdateResult(ctx, waiting); err != nil {
		t.Fatal(err)
	}
	if !load(t, s, id).UpdatedAt.Equal(row.UpdatedAt) {
		t.Fatal("重复的审批回调不应再次写入记录")
	}
	if err := s.UpdateResult(ctx, &pb.EventResult{EventId: id, Status: "completed", Outcome: new("failed"), Error: new("超时")}); err != nil {
		t.Fatal(err)
	}
	row = load(t, s, id)
	if row.ApprovalRequest != nil || row.DraftReply != nil || row.Error == nil || *row.Error != "超时" || row.CompletedAt == nil || *row.Outcome != "failed" {
		t.Fatal("终态应替换审批快照并保留失败信息")
	}
}

func TestListFiltersAndPagination(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	service, agent := uuid.NewString(), uuid.NewString()
	for i := range 5 {
		in := incoming()
		if i != 4 {
			in.ServiceId = service
		}
		insert(t, s, in)
		if i == 3 {
			continue
		}
		if err := s.SetTarget(ctx, in.EventId, agent); err != nil {
			t.Fatal(err)
		}
		if err := s.MarkDelivered(ctx, in.EventId); err != nil {
			t.Fatal(err)
		}
		if i != 2 {
			if err := s.UpdateResult(ctx, &pb.EventResult{EventId: in.EventId, Status: "in_progress"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	filter := &pb.ListEventsRequest{ServiceId: &service, DeliveryStatus: new("delivered"), Status: new("in_progress"), PageSize: 1}
	var first Event
	for page := int32(1); page <= 3; page++ {
		filter.Page = page
		rows, total, err := s.List(ctx, filter, service)
		if err != nil || total != 2 || (page <= 2 && len(rows) != 1) || (page == 3 && len(rows) != 0) {
			t.Fatalf("第 %d 页：总数 %d，返回 %d 条，错误 %v", page, total, len(rows), err)
		}
		if page == 1 {
			first = rows[0]
		}
		if page == 2 && (rows[0].EventID == first.EventID || rows[0].CreatedAt.After(first.CreatedAt)) {
			t.Fatal("应按创建时间倒序，分页不能重复")
		}
	}
	if rows, total, err := s.List(ctx, &pb.ListEventsRequest{}, service); err != nil || total != 5 || len(rows) != 5 {
		t.Fatalf("默认分页查询失败：%v", err)
	}
}

func TestMissingEvent(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	id := uuid.NewString()
	_, err := s.Get(ctx, id)
	for _, got := range []error{err, s.SetTarget(ctx, id, uuid.NewString()), s.MarkDelivered(ctx, id), s.MarkDeliveryFailed(ctx, id), s.UpdateResult(ctx, &pb.EventResult{EventId: id, Status: "blocked"})} {
		if !errors.Is(got, gorm.ErrRecordNotFound) {
			t.Fatalf("不存在的事件应返回记录不存在：%v", got)
		}
	}
}
