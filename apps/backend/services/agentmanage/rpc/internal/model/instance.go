package model

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrInstanceNotFound = errors.New("实例不存在")

type Instance struct {
	DeviceID     string `gorm:"primaryKey"`
	Name         string
	Endpoint     string
	AgentKeyHash []byte `json:"-"`
	Enabled      bool
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

func (Instance) TableName() string { return "agent_instance" }

type Store struct{ db *gorm.DB }

func NewStore(db *gorm.DB) *Store { return &Store{db: db} }

// 重新配对保留原启用状态，不能通过新配对码绕过禁用。
func (s *Store) UpsertInstance(ctx context.Context, instance Instance) error {
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "device_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"name", "endpoint", "agent_key_hash", "updated_at"}),
	}).Create(&instance).Error
}

func (s *Store) Get(ctx context.Context, id string) (*Instance, error) {
	var i Instance
	err := s.db.WithContext(ctx).Where("device_id = ?", id).Take(&i).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrInstanceNotFound
	}
	return &i, err
}

func (s *Store) List(ctx context.Context) ([]Instance, error) {
	var rows []Instance
	err := s.db.WithContext(ctx).Omit("AgentKeyHash").Order("device_id").Find(&rows).Error
	return rows, err
}

func (s *Store) change(ctx context.Context, id string, fields map[string]any) error {
	result := s.db.WithContext(ctx).Model(&Instance{}).Where("device_id = ?", id).Updates(fields)
	if result.Error == nil && result.RowsAffected == 0 {
		return ErrInstanceNotFound
	}
	return result.Error
}

func (s *Store) Update(ctx context.Context, r Instance) error {
	return s.change(ctx, r.DeviceID, map[string]any{"name": r.Name, "endpoint": r.Endpoint})
}

func (s *Store) Enable(ctx context.Context, id string, enabled bool) error {
	return s.change(ctx, id, map[string]any{"enabled": enabled})
}

func (s *Store) Delete(ctx context.Context, id string) error {
	return s.db.WithContext(ctx).Where("device_id = ?", id).Delete(&Instance{}).Error
}
