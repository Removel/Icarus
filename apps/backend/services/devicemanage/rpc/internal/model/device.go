package model

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrDeviceNotFound = errors.New("设备不存在")
	ErrAlreadyPaired  = errors.New("设备已配对")
)

type Device struct {
	DeviceID        string `gorm:"primaryKey"`
	DeviceName      string
	ServicePaired   bool
	UserLastLoginAt *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

func (Device) TableName() string { return "device" }

type Store struct{ db *gorm.DB }

func NewStore(db *gorm.DB) *Store { return &Store{db: db} }

// 设备只能由首次用户登录或首次服务配对创建。配对不代表用户登录。
func (s *Store) CreateDevice(ctx context.Context, id, name string, paired bool) error {
	// 首次登录的三个时间戳使用 PostgreSQL 同一事务时间，供失败补偿判断记录是否被复用。
	return s.db.WithContext(ctx).Exec(`INSERT INTO device (device_id, device_name, service_paired, user_last_login_at)
		VALUES (?, ?, ?, CASE WHEN ? THEN NULL ELSE now() END)`, id, name, paired, paired).Error
}

// DeleteDevice 只删除未被再次登录、改名或配对的首次登记记录。重复补偿无副作用。
func (s *Store) DeleteDevice(ctx context.Context, id string) error {
	return s.db.WithContext(ctx).Where(`device_id = ? AND NOT service_paired
		AND user_last_login_at = created_at AND updated_at = created_at`, id).Delete(&Device{}).Error
}

func (s *Store) RecordLogin(ctx context.Context, id string) error {
	result := s.db.WithContext(ctx).Model(&Device{}).Where("device_id = ?", id).
		UpdateColumn("user_last_login_at", gorm.Expr("GREATEST(clock_timestamp(), user_last_login_at + interval '1 microsecond')"))
	return checkUpdate(result)
}

func (s *Store) Get(ctx context.Context, id string) (*Device, error) {
	var d Device
	err := s.db.WithContext(ctx).Where("device_id = ?", id).Take(&d).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrDeviceNotFound
	}
	return &d, err
}

func (s *Store) List(ctx context.Context) ([]Device, error) {
	var rows []Device
	err := s.db.WithContext(ctx).Order("device_id").Find(&rows).Error
	return rows, err
}

func checkUpdate(result *gorm.DB) error {
	if result.Error == nil && result.RowsAffected == 0 {
		return ErrDeviceNotFound
	}
	return result.Error
}

func (s *Store) Rename(ctx context.Context, id, name string) error {
	result := s.db.WithContext(ctx).Exec(`UPDATE device SET device_name = ?,
		updated_at = CASE WHEN device_name IS DISTINCT FROM ? THEN clock_timestamp() ELSE updated_at END
		WHERE device_id = ?`, name, name, id)
	return checkUpdate(result)
}

// PairExisting 锁定目标设备后再消费配对码，避免同一设备并发配对消耗多个码。
func (s *Store) PairExisting(ctx context.Context, id string, consume func() error) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var device Device
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("service_paired").Where("device_id = ?", id).Take(&device).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrDeviceNotFound
		}
		if err != nil {
			return err
		}
		if device.ServicePaired {
			return ErrAlreadyPaired
		}
		if err := consume(); err != nil {
			return err
		}
		return checkUpdate(tx.Model(&Device{}).Where("device_id = ?", id).UpdateColumns(map[string]any{
			"service_paired": true, "updated_at": gorm.Expr("clock_timestamp()"),
		}))
	})
}

func (s *Store) Unpair(ctx context.Context, id string) error {
	result := s.db.WithContext(ctx).Exec(`UPDATE device SET service_paired = false,
		updated_at = CASE WHEN service_paired THEN clock_timestamp() ELSE updated_at END
		WHERE device_id = ?`, id)
	return checkUpdate(result)
}
