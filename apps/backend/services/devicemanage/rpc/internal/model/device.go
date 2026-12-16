package model

import (
	"context"
	"crypto/subtle"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrDeviceNotFound = errors.New("设备不存在")
	ErrSessionExpired = errors.New("登录态已过期")
	ErrSessionInvalid = errors.New("未认证或凭据无效")
)

const (
	sessionTTL         = 30 * 24 * time.Hour
	sessionRenewWindow = 7 * 24 * time.Hour
)

type Device struct {
	DeviceID        string `gorm:"primaryKey"`
	DeviceName      string
	UserLastLoginAt *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
	AccessKeyHash   *string
	LoginExpiresAt  *time.Time
	AllowControl    bool
	LocalAgent      bool
}

func (Device) TableName() string { return "device" }

type Session struct {
	DeviceID       string
	AllowControl   bool
	LocalAgent     bool
	LoginExpiresAt time.Time
}

type Store struct{ db *gorm.DB }

func NewStore(db *gorm.DB) *Store { return &Store{db: db} }

func lockDevice(tx *gorm.DB, id string) (*Device, error) {
	var device Device
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("device_id = ?", id).Take(&device).Error
	return &device, err
}

// CreateSession 原子创建新设备及其首个登录会话。
func (s *Store) CreateSession(ctx context.Context, id, name, keyHash string, localAgent bool) (*Session, error) {
	now := time.Now()
	expiresAt := now.Add(sessionTTL)
	device := Device{
		DeviceID: id, DeviceName: name, AccessKeyHash: &keyHash, LoginExpiresAt: &expiresAt,
		AllowControl: true, LocalAgent: localAgent, UserLastLoginAt: &now,
	}
	if err := s.db.WithContext(ctx).Create(&device).Error; err != nil {
		return nil, err
	}
	return &Session{
		DeviceID: id, AllowControl: device.AllowControl, LocalAgent: localAgent, LoginExpiresAt: expiresAt,
	}, nil
}

// ReopenSession 更换现有设备的凭据，保留 allow_control，并以本次声明更新 local_agent。
func (s *Store) ReopenSession(ctx context.Context, id, keyHash string, localAgent bool) (*Session, error) {
	var session *Session
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		device, err := lockDevice(tx, id)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrDeviceNotFound
		}
		if err != nil {
			return err
		}

		now := time.Now()
		expiresAt := now.Add(sessionTTL)
		values := map[string]any{
			"access_key_hash": keyHash, "login_expires_at": expiresAt,
			"local_agent": localAgent, "user_last_login_at": now,
		}
		if device.LocalAgent != localAgent {
			values["updated_at"] = now
		}
		if err := tx.Model(device).UpdateColumns(values).Error; err != nil {
			return err
		}
		session = &Session{
			DeviceID: id, AllowControl: device.AllowControl, LocalAgent: localAgent, LoginExpiresAt: expiresAt,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return session, nil
}

// CheckSession 锁定当前设备记录后验证并按需续期，避免并发重新登录或撤销造成旧凭据通过。
func (s *Store) CheckSession(ctx context.Context, id, keyHash string) (*Session, error) {
	var session *Session
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		device, err := lockDevice(tx, id)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrSessionExpired
		}
		if err != nil {
			return err
		}

		now := time.Now()
		if device.AccessKeyHash == nil || device.LoginExpiresAt == nil || !device.LoginExpiresAt.After(now) {
			return ErrSessionExpired
		}
		if subtle.ConstantTimeCompare([]byte(*device.AccessKeyHash), []byte(keyHash)) != 1 {
			return ErrSessionInvalid
		}
		if !device.LoginExpiresAt.After(now.Add(sessionRenewWindow)) {
			expiresAt := now.Add(sessionTTL)
			if err := tx.Model(device).UpdateColumn("login_expires_at", expiresAt).Error; err != nil {
				return err
			}
			device.LoginExpiresAt = &expiresAt
		}
		session = &Session{
			DeviceID: id, AllowControl: device.AllowControl, LocalAgent: device.LocalAgent,
			LoginExpiresAt: *device.LoginExpiresAt,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return session, nil
}

// CloseSession 只清除仍持有指定凭据的会话，旧退出请求不能清除重新登录的新会话。
func (s *Store) CloseSession(ctx context.Context, id, keyHash string) (bool, error) {
	result := s.db.WithContext(ctx).Model(&Device{}).
		Where("device_id = ? AND access_key_hash = ?", id, keyHash).
		UpdateColumns(map[string]any{"access_key_hash": nil, "login_expires_at": nil})
	return result.RowsAffected == 1, result.Error
}

// RevokeSession 是幂等操作，目标设备不存在或已退出也返回成功。
func (s *Store) RevokeSession(ctx context.Context, id string) error {
	return s.db.WithContext(ctx).Model(&Device{}).Where("device_id = ?", id).
		UpdateColumns(map[string]any{"access_key_hash": nil, "login_expires_at": nil}).Error
}

func (s *Store) ListSessions(ctx context.Context) ([]Session, error) {
	var sessions []Session
	err := s.db.WithContext(ctx).Model(&Device{}).
		Where("access_key_hash IS NOT NULL AND login_expires_at > ?", time.Now()).
		Order("device_id").Find(&sessions).Error
	return sessions, err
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
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		device, err := lockDevice(tx, id)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrDeviceNotFound
		}
		if err != nil {
			return err
		}
		if device.DeviceName == name {
			return nil
		}
		return checkUpdate(tx.Model(device).UpdateColumns(map[string]any{
			"device_name": name, "updated_at": time.Now(),
		}))
	})
}

func (s *Store) UpdatePermissions(ctx context.Context, id string, allowControl, localAgent bool) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		device, err := lockDevice(tx, id)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrDeviceNotFound
		}
		if err != nil {
			return err
		}
		if device.AllowControl == allowControl && device.LocalAgent == localAgent {
			return nil
		}
		return checkUpdate(tx.Model(device).UpdateColumns(map[string]any{
			"allow_control": allowControl, "local_agent": localAgent, "updated_at": time.Now(),
		}))
	})
}
