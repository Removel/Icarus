package rule

import "github.com/google/uuid"

// Rule 保存行为要求与自然语言适用条件，不执行条件表达式。
type Rule struct {
	MemoryID  uuid.UUID `gorm:"column:memory_id;type:uuid;primaryKey" json:"memory_id"`
	Content   string    `gorm:"column:content;type:text;not null" json:"content"`
	Condition *string   `gorm:"column:condition;type:text" json:"condition"`
}

func (Rule) TableName() string { return "rule" }
