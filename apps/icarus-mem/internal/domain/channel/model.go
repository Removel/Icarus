package channel

import (
	"time"

	"github.com/google/uuid"
)

// Channel 只保存主题身份及说明，成员关系由独立的关系登记表达。
type Channel struct {
	ID          uuid.UUID `json:"id" gorm:"column:id;type:uuid;primaryKey"`
	Name        string    `json:"name" gorm:"column:name;type:text;not null"`
	Description string    `json:"description" gorm:"column:description;type:text;not null"`
	Status      string    `json:"status" gorm:"column:status;type:text;not null;default:active"`
	CreatedAt   time.Time `json:"created_at" gorm:"column:created_at;type:timestamptz;not null;autoCreateTime"`
	UpdatedAt   time.Time `json:"updated_at" gorm:"column:updated_at;type:timestamptz;not null;autoUpdateTime"`
}

func (Channel) TableName() string { return "channel" }

// GraphProperties 返回本对象的图属性；不读取其他表或执行图操作。
func (c Channel) GraphProperties() map[string]any {
	return map[string]any{"id": c.ID, "name": c.Name, "description": c.Description, "status": c.Status, "created_at": c.CreatedAt, "updated_at": c.UpdatedAt}
}
