package event

import (
	"context"
	"sort"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// EventRepository 只操作自身单表；跨表一致性和事务生命周期由编排层负责。
type EventRepository struct{ db *gorm.DB }

func NewEventRepository(db *gorm.DB) *EventRepository { return &EventRepository{db: db} }

func (r *EventRepository) database(ctx context.Context, tx *gorm.DB) *gorm.DB {
	db := r.db
	if tx != nil {
		db = tx
	}
	// 不让 GORM 为批次或单次写入隐式启动事务，生命周期完全交给调用方。
	return db.Session(&gorm.Session{SkipDefaultTransaction: true}).WithContext(ctx)
}

func (r *EventRepository) Create(ctx context.Context, tx *gorm.DB, item *Event) error {
	if item == nil || item.MemoryID == uuid.Nil {
		return gorm.ErrInvalidData
	}
	return r.database(ctx, tx).Create(item).Error
}

// CreateBatch 不自行开启事务；未传 tx 时不承诺整个批次全有或全无。
func (r *EventRepository) CreateBatch(ctx context.Context, tx *gorm.DB, items []Event) error {
	if len(items) == 0 {
		return gorm.ErrEmptySlice
	}
	seen := make(map[uuid.UUID]bool, len(items))
	for _, item := range items {
		if item.MemoryID == uuid.Nil || seen[item.MemoryID] {
			return gorm.ErrInvalidData
		}
		seen[item.MemoryID] = true
	}
	return r.database(ctx, tx).CreateInBatches(&items, 100).Error
}

func (r *EventRepository) Get(ctx context.Context, tx *gorm.DB, id uuid.UUID) (*Event, error) {
	if id == uuid.Nil {
		return nil, gorm.ErrInvalidData
	}
	var item Event
	if err := r.database(ctx, tx).Where("memory_id = ?", id).First(&item).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

// GetBatch 空输入返回空数组；不连接主表，也不解释主表状态。
func (r *EventRepository) GetBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Event, error) {
	items := make([]Event, 0)
	if len(ids) == 0 {
		return items, nil
	}
	for _, id := range ids {
		if id == uuid.Nil {
			return nil, gorm.ErrInvalidData
		}
	}
	err := r.database(ctx, tx).Where("memory_id IN ?", ids).Order("memory_id ASC").Find(&items).Error
	return items, err
}

func (r *EventRepository) List(ctx context.Context, tx *gorm.DB, page, limit int) ([]Event, int64, error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	if page-1 > int(^uint(0)>>1)/limit {
		return nil, 0, gorm.ErrInvalidData
	}
	query := r.database(ctx, tx).Model(&Event{})
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	items := make([]Event, 0)
	err := query.Order("memory_id ASC").Offset((page - 1) * limit).Limit(limit).Find(&items).Error
	return items, total, err
}

func validFields(fields map[string]any) bool {
	if len(fields) == 0 {
		return false
	}
	for key := range fields {
		switch key {
		case "content", "time_text", "time_range":
		default:
			return false
		}
	}
	return true
}

// Update 使用白名单 map 保留零值和 SQL NULL，禁止更新共享主键。
func (r *EventRepository) Update(ctx context.Context, tx *gorm.DB, id uuid.UUID, fields map[string]any) error {
	if id == uuid.Nil || !validFields(fields) {
		return gorm.ErrInvalidData
	}
	result := r.database(ctx, tx).Model(&Event{}).Where("memory_id = ?", id).Updates(fields)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// UpdateBatch 固定主键顺序，直接复用传入 tx；没有 tx 时允许部分成功，不创建子事务。
func (r *EventRepository) UpdateBatch(ctx context.Context, tx *gorm.DB, updates map[uuid.UUID]map[string]any) error {
	if len(updates) == 0 {
		return gorm.ErrEmptySlice
	}
	ids := make([]uuid.UUID, 0, len(updates))
	for id, fields := range updates {
		if id == uuid.Nil || !validFields(fields) {
			return gorm.ErrInvalidData
		}
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
	for _, id := range ids {
		if err := r.Update(ctx, tx, id, updates[id]); err != nil {
			return err
		}
	}
	return nil
}

// Delete 仅物理删除自身行，不删除 memory 或 link。
func (r *EventRepository) Delete(ctx context.Context, tx *gorm.DB, id uuid.UUID) error {
	if id == uuid.Nil {
		return gorm.ErrInvalidData
	}
	result := r.database(ctx, tx).Where("memory_id = ?", id).Delete(&Event{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// DeleteBatch 空列表必须拒绝；部分 ID 不存在时返回未找到，没有 tx 时不能回滚已删除行。
func (r *EventRepository) DeleteBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return gorm.ErrEmptySlice
	}
	seen := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		if id == uuid.Nil {
			return gorm.ErrInvalidData
		}
		seen[id] = true
	}
	result := r.database(ctx, tx).Where("memory_id IN ?", ids).Delete(&Event{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != int64(len(seen)) {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// SearchMemoryIDs 按词元模糊匹配事件内容与时间表达，返回去重后的 memory_id 列表。
func (r *EventRepository) SearchMemoryIDs(ctx context.Context, tx *gorm.DB, tokens []string, limit int) ([]uuid.UUID, error) {
	return r.SearchMemoryIDsPage(ctx, tx, tokens, nil, uuid.Nil, limit)
}

// SearchMemoryIDsPage 支持可选 allowedIDs 与 keyset 游标 beforeID 的分页只读检索。
func (r *EventRepository) SearchMemoryIDsPage(ctx context.Context, tx *gorm.DB, tokens []string, allowedIDs []uuid.UUID, beforeID uuid.UUID, limit int) ([]uuid.UUID, error) {
	if len(tokens) == 0 {
		return []uuid.UUID{}, nil
	}
	if r == nil || (r.db == nil && tx == nil) {
		return nil, gorm.ErrInvalidDB
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	q := r.database(ctx, tx).Model(&Event{})
	if len(allowedIDs) > 0 {
		q = q.Where("memory_id IN ?", allowedIDs)
	}
	if beforeID != uuid.Nil {
		q = q.Where("memory_id < ?", beforeID)
	}
	orGroup := q.Session(&gorm.Session{NewDB: true})
	added := 0
	for _, raw := range tokens {
		tok := strings.TrimSpace(raw)
		if tok == "" {
			continue
		}
		pat := "%" + escapeILIKE(tok) + "%"
		cond := `content ILIKE ? ESCAPE '\' OR COALESCE(time_text, '') ILIKE ? ESCAPE '\'`
		if added == 0 {
			orGroup = orGroup.Where(cond, pat, pat)
		} else {
			orGroup = orGroup.Or(cond, pat, pat)
		}
		added++
	}
	if added == 0 {
		return []uuid.UUID{}, nil
	}
	var ids []uuid.UUID
	err := q.Where(orGroup).Order("memory_id DESC").Limit(limit).Pluck("memory_id", &ids).Error
	return ids, err
}

func escapeILIKE(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}
