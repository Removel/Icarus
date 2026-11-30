package entity

import (
	"github.com/google/uuid"
	"gorm.io/datatypes"
)

// Entity 保存实体或属性节点；共享主键由调用方传入，不导入主表关联对象。
type Entity struct {
	MemoryID   uuid.UUID `gorm:"column:memory_id;type:uuid;primaryKey" json:"memory_id"`
	NodeType   string    `gorm:"column:node_type;type:text;not null" json:"node_type"`
	EntityType *string   `gorm:"column:entity_type;type:text" json:"entity_type"`
	Name       *string   `gorm:"column:name;type:text" json:"name"`
	AttrKey    *string   `gorm:"column:attr_key;type:text" json:"attr_key"`
	// 零长度表示 SQL NULL，文本 null 表示 JSON null，两者不能混用。
	AttrValue datatypes.JSON `gorm:"column:attr_value;type:jsonb" json:"attr_value"`
}

func (Entity) TableName() string { return "entity" }
