package model

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const identityTypeUser = "user"

type Identity struct {
	ID           uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	IdentityType string    `gorm:"size:16;uniqueIndex;not null"`
	Username     *string   `gorm:"size:64;uniqueIndex"`
	PasswordHash *string   `gorm:"type:text" json:"-"`
	Enabled      bool      `gorm:"not null;default:true"`
	CreatedAt    time.Time `gorm:"not null;default:now()"`
	UpdatedAt    time.Time `gorm:"not null;default:now()"`
}

func (Identity) TableName() string {
	return "identity"
}

type IdentityModel struct {
	db *gorm.DB
}

func NewIdentityModel(db *gorm.DB) *IdentityModel {
	return &IdentityModel{db: db}
}

// FindUserByUsername 未找到用户时返回 (nil, nil)，查询失败时返回存储错误。
func (m *IdentityModel) FindUserByUsername(ctx context.Context, username string) (*Identity, error) {
	var user Identity
	err := m.db.WithContext(ctx).
		Where(&Identity{IdentityType: identityTypeUser, Username: &username}).
		Take(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &user, nil
}

// InitIdentity 只创建缺失的用户，不覆盖已有账号或密码。
func (m *IdentityModel) InitIdentity(ctx context.Context, username, passwordHash string) error {
	user := Identity{IdentityType: identityTypeUser, Username: &username, PasswordHash: &passwordHash}
	return m.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "identity_type"}},
		DoNothing: true,
	}).Create(&user).Error
}
