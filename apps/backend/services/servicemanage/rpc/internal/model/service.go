package model

import (
	"context"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Service struct {
	ServiceID         string `gorm:"type:uuid;primaryKey"`
	ServiceName       string `gorm:"unique;not null"`
	URL               *string
	AllowAgentControl bool
	AllowUserControl  bool
	ServiceKeyHash    string  `gorm:"unique" json:"-"`
	UserKeyHash       *string `gorm:"unique" json:"-"`
	UserKeyEncrypted  []byte  `json:"-"`
	AgentKeyEncrypted []byte  `json:"-"`
	Enabled           bool    `gorm:"default:true"`
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

func (Service) TableName() string { return "service" }

type Store struct{ db *gorm.DB }

func NewStore(db *gorm.DB) *Store {
	// 仅在服务模型内把唯一约束冲突转换为 gorm.ErrDuplicatedKey。
	db = db.Session(&gorm.Session{})
	db.TranslateError = true
	return &Store{db: db}
}

func (s *Store) ByName(ctx context.Context, name string) (*Service, error) {
	return s.find(ctx, map[string]any{"service_name": name})
}

func (s *Store) Create(ctx context.Context, service *Service) error {
	if service.ServiceID == "" {
		service.ServiceID = uuid.NewString()
	}
	return s.db.WithContext(ctx).Create(service).Error
}

func (s *Store) Get(ctx context.Context, id string) (*Service, error) {
	return s.find(ctx, map[string]any{"service_id": id})
}

func (s *Store) ByServiceKeyHash(ctx context.Context, hash string) (*Service, error) {
	return s.find(ctx, map[string]any{"service_key_hash": hash})
}

func (s *Store) ByUserKeyHash(ctx context.Context, hash string) (*Service, error) {
	return s.find(ctx, map[string]any{"user_key_hash": hash})
}

func (s *Store) find(ctx context.Context, where map[string]any) (*Service, error) {
	var row Service
	if err := s.db.WithContext(ctx).Where(where).Take(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *Store) List(ctx context.Context) ([]Service, error) {
	var rows []Service
	err := s.db.WithContext(ctx).Omit("ServiceKeyHash", "UserKeyHash", "UserKeyEncrypted", "AgentKeyEncrypted").Find(&rows).Error
	return rows, err
}

// ListControllable 仅筛选注册权限，在线状态由 Redis 决定。
func (s *Store) ListControllable(ctx context.Context) ([]Service, error) {
	var rows []Service
	err := s.db.WithContext(ctx).Select("ServiceID", "ServiceName").
		Where(&Service{Enabled: true, AllowAgentControl: true}).Find(&rows).Error
	return rows, err
}

// Update 锁定最新记录再修改，避免权限变更与密钥重置互相覆盖。
func (s *Store) Update(ctx context.Context, id string, change func(*Service) error) (*Service, error) {
	var row Service
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where(map[string]any{"service_id": id}).Take(&row).Error; err != nil {
			return err
		}
		if err := change(&row); err != nil {
			return err
		}
		// 显式写入 false 和 nil，并取回数据库实际保存的更新时间。
		row.ServiceID = id
		return tx.Model(&row).Clauses(clause.Returning{}).
			Select("*").Omit("ServiceID", "CreatedAt").Updates(&row).Error
	})
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *Store) Delete(ctx context.Context, id string) error {
	result := s.db.WithContext(ctx).Where(map[string]any{"service_id": id}).Delete(&Service{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}
