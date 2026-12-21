package entity

import (
	"context"
	"sort"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// EntityRepository 只操作自身单表；跨表一致性和事务生命周期由编排层负责。
type EntityRepository struct{ db *gorm.DB }

func NewEntityRepository(db *gorm.DB) *EntityRepository { return &EntityRepository{db: db} }

func (r *EntityRepository) database(ctx context.Context, tx *gorm.DB) *gorm.DB {
	db := r.db
	if tx != nil {
		db = tx
	}
	// 不让 GORM 为批次或单次写入隐式启动事务，生命周期完全交给调用方。
	return db.Session(&gorm.Session{SkipDefaultTransaction: true}).WithContext(ctx)
}

func (r *EntityRepository) Create(ctx context.Context, tx *gorm.DB, item *Entity) error {
	if item == nil || item.MemoryID == uuid.Nil {
		return gorm.ErrInvalidData
	}
	return r.database(ctx, tx).Create(item).Error
}

// CreateBatch 不自行开启事务；未传 tx 时不承诺整个批次全有或全无。
func (r *EntityRepository) CreateBatch(ctx context.Context, tx *gorm.DB, items []Entity) error {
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

func (r *EntityRepository) Get(ctx context.Context, tx *gorm.DB, id uuid.UUID) (*Entity, error) {
	if id == uuid.Nil {
		return nil, gorm.ErrInvalidData
	}
	var item Entity
	if err := r.database(ctx, tx).Where("memory_id = ?", id).First(&item).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

// GetBatch 空输入返回空数组；不连接主表，也不解释主表状态。
func (r *EntityRepository) GetBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Entity, error) {
	items := make([]Entity, 0)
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

func (r *EntityRepository) List(ctx context.Context, tx *gorm.DB, page, limit int) ([]Entity, int64, error) {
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
	query := r.database(ctx, tx).Model(&Entity{})
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	items := make([]Entity, 0)
	err := query.Order("memory_id ASC").Offset((page - 1) * limit).Limit(limit).Find(&items).Error
	return items, total, err
}

func validFields(fields map[string]any) bool {
	if len(fields) == 0 {
		return false
	}
	for key := range fields {
		switch key {
		case "node_type", "entity_type", "name", "attr_key", "attr_value":
		default:
			return false
		}
	}
	return true
}

// Update 使用白名单 map 保留零值和 SQL NULL，禁止更新共享主键。
func (r *EntityRepository) Update(ctx context.Context, tx *gorm.DB, id uuid.UUID, fields map[string]any) error {
	if id == uuid.Nil || !validFields(fields) {
		return gorm.ErrInvalidData
	}
	result := r.database(ctx, tx).Model(&Entity{}).Where("memory_id = ?", id).Updates(fields)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// UpdateBatch 固定主键顺序，直接复用传入 tx；没有 tx 时允许部分成功，不创建子事务。
func (r *EntityRepository) UpdateBatch(ctx context.Context, tx *gorm.DB, updates map[uuid.UUID]map[string]any) error {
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
func (r *EntityRepository) Delete(ctx context.Context, tx *gorm.DB, id uuid.UUID) error {
	if id == uuid.Nil {
		return gorm.ErrInvalidData
	}
	result := r.database(ctx, tx).Where("memory_id = ?", id).Delete(&Entity{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// DeleteBatch 空列表必须拒绝；部分 ID 不存在时返回未找到，没有 tx 时不能回滚已删除行。
func (r *EntityRepository) DeleteBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) error {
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
	result := r.database(ctx, tx).Where("memory_id IN ?", ids).Delete(&Entity{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != int64(len(seen)) {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// ViewMemoryIDs 限定实体子类，供编排层在文本、向量候选截断前使用。
func (r *EntityRepository) ViewMemoryIDs(ctx context.Context, tx *gorm.DB, view string) (*gorm.DB, error) {
	if r == nil || (r.db == nil && tx == nil) {
		return nil, gorm.ErrInvalidDB
	}
	query := r.database(ctx, tx).Model(&Entity{}).Select("memory_id")
	switch view {
	case "attribute":
		return query.Where("node_type = 'attribute'"), nil
	case "person":
		return query.Where("node_type = 'entity' AND lower(btrim(entity_type)) = 'person'"), nil
	case "thing":
		return query.Where("node_type = 'entity' AND lower(btrim(entity_type)) <> 'person'"), nil
	default:
		return nil, gorm.ErrInvalidData
	}
}

// SearchMemoryIDs 按词元模糊匹配实体名称、类型与属性键值，返回 memory_id 列表。
func (r *EntityRepository) SearchMemoryIDs(ctx context.Context, tx *gorm.DB, tokens []string, limit int) ([]uuid.UUID, error) {
	return r.SearchMemoryIDsPage(ctx, tx, tokens, nil, uuid.Nil, limit)
}

func (r *EntityRepository) SearchMemoryIDsPage(ctx context.Context, tx *gorm.DB, tokens []string, allowedIDs []uuid.UUID, beforeID uuid.UUID, limit int) ([]uuid.UUID, error) {
	if len(tokens) == 0 {
		return []uuid.UUID{}, nil
	}
	if r == nil || (r.db == nil && tx == nil) {
		return nil, gorm.ErrInvalidDB
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	q := r.database(ctx, tx).Model(&Entity{})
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
		cond := `COALESCE(name, '') ILIKE ? ESCAPE '\' OR COALESCE(entity_type, '') ILIKE ? ESCAPE '\' OR COALESCE(attr_key, '') ILIKE ? ESCAPE '\' OR COALESCE(attr_value::text, '') ILIKE ? ESCAPE '\'`
		if added == 0 {
			orGroup = orGroup.Where(cond, pat, pat, pat, pat)
		} else {
			orGroup = orGroup.Or(cond, pat, pat, pat, pat)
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
