package model

import (
	"context"
	"errors"
	"time"

	pb "github.com/Removel/Icarus/apps/backend/services/event/rpc/eventpb"

	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	DeliveryPending   = "pending"
	DeliveryDelivered = "delivered"
	DeliveryFailed    = "failed"
)

var ErrTargetConflict = errors.New("事件投递目标与已记录的目标不一致")
var ErrTaskConflict = errors.New("聊天回调与已关联的任务不一致")

type Event struct {
	EventID      string  `gorm:"type:uuid;primaryKey"`
	ServiceID    string  `gorm:"type:uuid;not null;uniqueIndex:idx_event_chat_submission,priority:1,where:kind = 'chat'"`
	Kind         string  `gorm:"default:observation;not null"`
	WorkspaceKey *string `gorm:"uniqueIndex:idx_event_chat_submission,priority:2"`
	SubmissionID *string `gorm:"uniqueIndex:idx_event_chat_submission,priority:4"`
	RequestHash  *string
	QueuedAt     *time.Time
	Source       string
	IdentityType string
	Sender       string
	UserID       *string
	Priority     string `gorm:"default:normal"`
	Content      string
	Metadata     map[string]string `gorm:"type:jsonb;serializer:json;not null"`

	TargetServiceID *string `gorm:"type:uuid"`
	DeliveryStatus  string

	ChannelID       *string
	SessionID       *string `gorm:"uniqueIndex:idx_event_chat_submission,priority:3"`
	TaskID          *string
	Status          *string
	Outcome         *string
	Summary         *string
	DraftReply      *string
	ApprovalRequest *pb.ApprovalRequest `gorm:"type:jsonb;serializer:json"`
	Error           *string

	OccurredAt  time.Time
	CreatedAt   time.Time
	DeliveredAt *time.Time
	CompletedAt *time.Time
	UpdatedAt   time.Time
}

func (Event) TableName() string { return "event" }

type Store struct{ db *gorm.DB }

func NewStore(db *gorm.DB) *Store { return &Store{db: db} }

// ReserveChat 先登记无正文的投递记录。唯一索引串行化同一提交的并发请求。
func (s *Store) ReserveChat(ctx context.Context, in *pb.IncomingEvent, fingerprint string) (*Event, error) {
	occurredAt, err := time.Parse(time.RFC3339Nano, in.OccurredAt)
	if err != nil {
		return nil, err
	}
	row := Event{
		EventID: in.EventId, ServiceID: in.ServiceId, Source: in.Source, IdentityType: in.IdentityType,
		Kind: "chat", Sender: in.Source, Priority: in.Priority, Metadata: map[string]string{},
		WorkspaceKey: in.WorkspaceKey, SessionID: in.SessionId, SubmissionID: in.SubmissionId,
		RequestHash: &fingerprint, OccurredAt: occurredAt.UTC(), DeliveryStatus: DeliveryPending,
	}
	db := s.db.WithContext(ctx)
	result := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
	if result.Error != nil || result.RowsAffected == 1 {
		return &row, result.Error
	}
	var previous Event
	err = db.Where("kind = 'chat' AND service_id = ? AND workspace_key = ? AND session_id = ? AND submission_id = ?",
		in.ServiceId, in.GetWorkspaceKey(), in.GetSessionId(), in.GetSubmissionId()).Take(&previous).Error
	return &previous, err
}

func (s *Store) MarkQueued(ctx context.Context, id string) error {
	return s.db.WithContext(ctx).Model(&Event{}).Where("event_id = ? AND queued_at IS NULL", id).
		Update("queued_at", time.Now().UTC()).Error
}

// Create 仅用于观测事件。聊天已在发布前登记，不能再次写入原始载荷。
func (s *Store) Create(ctx context.Context, in *pb.IncomingEvent) (bool, error) {
	if in.Kind == "chat" {
		return false, nil
	}
	occurredAt, err := time.Parse(time.RFC3339Nano, in.GetOccurredAt())
	if err != nil {
		return false, err
	}
	row := Event{
		EventID: in.EventId, ServiceID: in.ServiceId, Source: in.Source, IdentityType: in.IdentityType,
		Sender: in.Sender, UserID: in.UserId, Priority: in.Priority, Content: in.Content,
		Metadata: in.Metadata, OccurredAt: occurredAt.UTC(), DeliveryStatus: DeliveryPending,
	}
	if row.Metadata == nil {
		row.Metadata = map[string]string{}
	}
	result := s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "event_id"}}, DoNothing: true,
	}).Create(&row)
	return result.RowsAffected == 1, result.Error
}

func (s *Store) Get(ctx context.Context, id string) (*Event, error) {
	var row Event
	if err := s.db.WithContext(ctx).Where(map[string]any{"event_id": id}).Take(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

// List 先统计匹配总数，再按入库时间倒序分页。同一时间以事件 ID 确定顺序。
func (s *Store) List(ctx context.Context, in *pb.ListEventsRequest, viewerServiceID string) ([]Event, int64, error) {
	// 权限过滤必须早于计数和分页，不能通过 service_id 筛选绕过。
	query := s.db.WithContext(ctx).Model(&Event{}).Where("(kind <> 'chat' OR service_id = ?)", viewerServiceID)
	if in.ServiceId != nil {
		query = query.Where(map[string]any{"service_id": *in.ServiceId})
	}
	if in.DeliveryStatus != nil {
		query = query.Where(map[string]any{"delivery_status": *in.DeliveryStatus})
	}
	if in.Status != nil {
		query = query.Where(map[string]any{"status": *in.Status})
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	page, size := max(1, int(in.Page)), int(in.PageSize)
	if size <= 0 {
		size = 20
	}
	var rows []Event
	err := query.Order(clause.OrderByColumn{Column: clause.Column{Name: "created_at"}, Desc: true}).
		Order(clause.OrderByColumn{Column: clause.Column{Name: "event_id"}, Desc: true}).
		Offset((page - 1) * size).Limit(size).Find(&rows).Error
	return rows, total, err
}

// 同一事件的投递确认与回调可能并发到达，锁定记录后再判断状态并只写各自的列。
func (s *Store) change(ctx context.Context, id string, apply func(*gorm.DB, *Event) error) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row Event
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Omit("Content", "Metadata").
			Where(map[string]any{"event_id": id}).Take(&row).Error
		if err != nil {
			return err
		}
		return apply(tx.Model(&row), &row)
	})
}

func (s *Store) SetTarget(ctx context.Context, id, serviceID string) error {
	return s.change(ctx, id, func(tx *gorm.DB, row *Event) error {
		if row.TargetServiceID != nil {
			if *row.TargetServiceID != serviceID {
				return ErrTargetConflict
			}
			return nil
		}
		return tx.Update("TargetServiceID", serviceID).Error
	})
}

func (s *Store) MarkDelivered(ctx context.Context, id string) error {
	return s.change(ctx, id, func(tx *gorm.DB, row *Event) error {
		if row.DeliveryStatus == DeliveryDelivered {
			return nil
		}
		return tx.Updates(Event{DeliveryStatus: DeliveryDelivered, DeliveredAt: new(time.Now().UTC())}).Error
	})
}

func (s *Store) MarkDeliveryFailed(ctx context.Context, id string) error {
	return s.change(ctx, id, func(tx *gorm.DB, row *Event) error {
		if row.DeliveryStatus != DeliveryPending {
			return nil
		}
		return tx.Update("DeliveryStatus", DeliveryFailed).Error
	})
}

// UpdateResult 将回调作为完整快照写入，显式清空不再适用的可选字段。
func (s *Store) UpdateResult(ctx context.Context, result *pb.EventResult) error {
	return s.change(ctx, result.GetEventId(), func(tx *gorm.DB, row *Event) error {
		if row.Status != nil && (*row.Status == "completed" || proto.Equal(row.Result(), result)) {
			return nil
		}
		if row.Kind == "chat" && row.TaskID != nil && *row.TaskID != result.GetTaskId() {
			return ErrTaskConflict
		}
		update := Event{
			ChannelID: result.ChannelId, SessionID: result.SessionId, TaskID: result.TaskId,
			Status: &result.Status, Outcome: result.Outcome, Summary: &result.Summary,
			DraftReply: result.DraftReply, ApprovalRequest: result.ApprovalRequest, Error: result.Error,
		}
		if result.Status == "completed" {
			update.CompletedAt = new(time.Now().UTC())
		}
		fields := []string{"ChannelID", "SessionID", "TaskID", "Status", "Outcome", "Summary",
			"DraftReply", "ApprovalRequest", "Error", "CompletedAt"}
		if row.Kind == "chat" && row.DeliveryStatus != DeliveryDelivered {
			// HTTP accepted 只代表内存登记，任务关联（或明确的终态）才确认聊天投递。
			update.DeliveryStatus, update.DeliveredAt = DeliveryDelivered, new(time.Now().UTC())
			fields = append(fields, "DeliveryStatus", "DeliveredAt")
		}
		return tx.Select(fields).Updates(&update).Error
	})
}

// Result 返回最近一次回调的完整快照；首次回调前没有结果。
func (e *Event) Result() *pb.EventResult {
	if e.Status == nil {
		return nil
	}
	result := &pb.EventResult{
		EventId: e.EventID, Status: *e.Status, Outcome: e.Outcome, ChannelId: e.ChannelID,
		SessionId: e.SessionID, TaskId: e.TaskID, DraftReply: e.DraftReply,
		ApprovalRequest: e.ApprovalRequest, Error: e.Error,
	}
	if e.Summary != nil {
		result.Summary = *e.Summary
	}
	return result
}
