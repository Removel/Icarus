package event

import "github.com/google/uuid"

// Event 保存事件正文与原生 PostgreSQL 时间范围文本，不包含跨表关联。
type Event struct {
	MemoryID  uuid.UUID `gorm:"column:memory_id;type:uuid;primaryKey" json:"memory_id"`
	Content   string    `gorm:"column:content;type:text;not null" json:"content"`
	TimeText  *string   `gorm:"column:time_text;type:text" json:"time_text"`
	TimeRange *string   `gorm:"column:time_range;type:tstzrange" json:"time_range"`
}

func (Event) TableName() string { return "event" }
