// Package memory 定义记忆条目的通用元数据模型。
package memory

import (
	"time"

	"github.com/google/uuid"
	"github.com/pgvector/pgvector-go"
)

// Memory 对应 memory 主表，不保存各类记忆的语义正文。
// UUIDv7 由写入方生成；不嵌入 gorm.Model，也不使用 DeletedAt。
type Memory struct {
	ID          uuid.UUID        `gorm:"column:id;type:uuid;primaryKey"`                             // 条目的唯一身份，应用生成 UUIDv7。
	Kind        string           `gorm:"column:kind;type:text;not null"`                             // entity / event / rule / knowledge，创建后不原地改类。
	Status      string           `gorm:"column:status;type:text;not null;default:active"`            // active / archived / deleted，表示管理状态。
	Tier        string           `gorm:"column:tier;type:text;not null"`                             // short / mid / long，由写入方或类型策略给出。
	Importance  float32          `gorm:"column:importance;type:real;not null"`                       // 重要性，范围 0～1。
	SourceTrust float32          `gorm:"column:source_trust;type:real;not null"`                     // 来源可信度，范围 0～1。
	Source      string           `gorm:"column:source;type:text;not null"`                           // 来源类别，不预先封闭枚举。
	SourceRef   *string          `gorm:"column:source_ref;type:text"`                                // 可空的来源定位引用，不是幂等键。
	DecayDays   *float32         `gorm:"column:decay_days;type:real"`                                // 半衰期，有限正数，单位天；nil 表示不衰减。
	LastUsedAt  *time.Time       `gorm:"column:last_used_at;type:timestamptz"`                       // 最近真正使用的时刻；尚未使用时为 nil。
	UseCount    int32            `gorm:"column:use_count;type:integer;not null;default:0"`           // 真正使用的累计次数，不是搜索命中次数。
	CreatedAt   time.Time        `gorm:"column:created_at;type:timestamptz;not null;autoCreateTime"` // 实际写入时间，不是事件发生时间。
	UpdatedAt   time.Time        `gorm:"column:updated_at;type:timestamptz;not null;autoUpdateTime"` // 最近修改时间，不参与衰减计算。
	Embedding   *pgvector.Vector `gorm:"column:embedding;type:vector"`                               // 可空的检索向量；维度由后续 DDL 确定。
}

// TableName 显式使用单数表名，不采用 GORM 默认的 memories。
func (Memory) TableName() string {
	return "memory"
}

// GraphProperties 返回本对象的图属性；不读取其他表或执行图操作。
func (m Memory) GraphProperties() map[string]any {
	props := map[string]any{"id": m.ID, "kind": m.Kind, "status": m.Status, "tier": m.Tier, "importance": m.Importance, "source_trust": m.SourceTrust, "source": m.Source, "source_ref": m.SourceRef, "decay_days": m.DecayDays, "last_used_at": m.LastUsedAt, "use_count": m.UseCount, "created_at": m.CreatedAt, "updated_at": m.UpdatedAt, "embedding": nil}
	if m.Embedding != nil {
		props["embedding"] = m.Embedding.Slice()
	}
	return props
}
