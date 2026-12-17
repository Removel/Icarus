package link

import (
	"time"

	"github.com/google/uuid"
)

// Link 只保存关系自身，不拥有端点，也不触发端点状态变更。
type Link struct {
	ID          uuid.UUID `json:"id" gorm:"column:id;type:uuid;primaryKey"`
	FromKind    string    `json:"from_kind" gorm:"column:from_kind;type:text;not null"`
	FromRef     uuid.UUID `json:"from_ref" gorm:"column:from_ref;type:uuid;not null"`
	ToKind      string    `json:"to_kind" gorm:"column:to_kind;type:text;not null"`
	ToRef       uuid.UUID `json:"to_ref" gorm:"column:to_ref;type:uuid;not null"`
	Category    string    `json:"category" gorm:"column:category;type:text;not null"`
	Description string    `json:"description" gorm:"column:description;type:text;not null"`
	Status      string    `json:"status" gorm:"column:status;type:text;not null;default:active"`
	Source      string    `json:"source" gorm:"column:source;type:text;not null"`
	SourceRef   *string   `json:"source_ref" gorm:"column:source_ref;type:text"`
	CreatedAt   time.Time `json:"created_at" gorm:"column:created_at;type:timestamptz;not null;autoCreateTime"`
	UpdatedAt   time.Time `json:"updated_at" gorm:"column:updated_at;type:timestamptz;not null;autoUpdateTime"`
}

func (Link) TableName() string { return "link" }

// GraphProperties 返回本对象的图属性；不读取其他表或执行图操作。
func (l Link) GraphProperties() map[string]any {
	return map[string]any{"id": l.ID, "from_kind": l.FromKind, "from_ref": l.FromRef, "to_kind": l.ToKind, "to_ref": l.ToRef, "category": l.Category, "description": l.Description, "status": l.Status, "source": l.Source, "source_ref": l.SourceRef, "created_at": l.CreatedAt, "updated_at": l.UpdatedAt}
}
