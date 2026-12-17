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

type Event struct {
	EventID      string `gorm:"type:uuid;primaryKey"`
	ServiceID    string `gorm:"type:uuid;not null"`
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
	SessionID       *string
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

// Create 返回是否首次入库。重复消费时保留原始内容和已有进度。
func (s *Store) Create(ctx context.Context, in *pb.IncomingEvent) (bool, error) {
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
func (s *Store) List(ctx context.Context, in *pb.ListEventsRequest) ([]Event, int64, error) {
	query := s.db.WithContext(ctx).Model(&Event{})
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
		update := Event{
			ChannelID: result.ChannelId, SessionID: result.SessionId, TaskID: result.TaskId,
			Status: &result.Status, Outcome: result.Outcome, Summary: &result.Summary,
			DraftReply: result.DraftReply, ApprovalRequest: result.ApprovalRequest, Error: result.Error,
		}
		if result.Status == "completed" {
			update.CompletedAt = new(time.Now().UTC())
		}
		return tx.Select("ChannelID", "SessionID", "TaskID", "Status", "Outcome", "Summary",
			"DraftReply", "ApprovalRequest", "Error", "CompletedAt").Updates(&update).Error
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
