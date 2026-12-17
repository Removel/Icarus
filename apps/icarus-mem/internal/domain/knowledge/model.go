package knowledge

import (
	"github.com/google/uuid"
	"github.com/lib/pq"
)

// Knowledge 只登记 Wiki 版本入口；共享 memory_id，不保存正文或关联对象。
type Knowledge struct {
	MemoryID         uuid.UUID      `json:"memory_id" gorm:"column:memory_id;type:uuid;primaryKey"`
	Title            string         `json:"title" gorm:"column:title;type:text;not null"`
	Description      string         `json:"description" gorm:"column:description;type:text;not null"`
	Tags             pq.StringArray `json:"tags" gorm:"column:tags;type:text[];not null;default:'{}'"`
	DocumentPath     string         `json:"document_path" gorm:"column:document_path;type:text;not null"`
	DocumentRevision string         `json:"document_revision" gorm:"column:document_revision;type:text;not null"`
	ContentHash      string         `json:"content_hash" gorm:"column:content_hash;type:text;not null"`
}

func (Knowledge) TableName() string { return "knowledge" }

// GraphProperties 返回本对象的图属性；不读取其他表或执行图操作。
func (k Knowledge) GraphProperties() map[string]any {
	return map[string]any{"title": k.Title, "description": k.Description, "tags": []string(k.Tags), "document_path": k.DocumentPath, "document_revision": k.DocumentRevision, "content_hash": k.ContentHash}
}
