package channel

import (
	"context"
	"sort"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ChannelRepository 仅访问本表，连接由构造函数注入，事务始终由调用方管理。
type ChannelRepository struct{ db *gorm.DB }

func NewChannelRepository(db *gorm.DB) *ChannelRepository { return &ChannelRepository{db: db} }

// query 优先使用传入事务；禁用隐式写事务，不开启、提交或回滚事务。
func (r *ChannelRepository) query(ctx context.Context, tx *gorm.DB) (*gorm.DB, error) {
	db := tx
	if db == nil && r != nil {
		db = r.db
	}
	if db == nil {
		return nil, gorm.ErrInvalidDB
	}
	return db.Session(&gorm.Session{SkipDefaultTransaction: true}).WithContext(ctx), nil
}

// Create 写入单行，主键由调用方或 service 提供。
func (r *ChannelRepository) Create(ctx context.Context, tx *gorm.DB, item *Channel) error {
	if err := normalizeCreate(item); err != nil {
		return err
	}
	if item.ID == uuid.Nil || item.ID.Version() != 7 {
		return gorm.ErrInvalidData
	}
	query, err := r.query(ctx, tx)
	if err != nil {
		return err
	}
	return query.Create(item).Error
}

// CreateBatch 单次最多 100 行，不在本层开启事务。
func (r *ChannelRepository) CreateBatch(ctx context.Context, tx *gorm.DB, items []Channel) error {
	if len(items) == 0 {
		return gorm.ErrEmptySlice
	}
	if len(items) > 100 {
		return gorm.ErrInvalidData
	}
	seen := make(map[uuid.UUID]bool, len(items))
	for i := range items {
		item := &items[i]
		if err := normalizeCreate(item); err != nil {
			return err
		}
		if item.ID == uuid.Nil || item.ID.Version() != 7 || seen[item.ID] {
			return gorm.ErrInvalidData
		}
		seen[item.ID] = true
	}
	query, err := r.query(ctx, tx)
	if err != nil {
		return err
	}
	return query.CreateInBatches(&items, 100).Error
}

// GetBatchAnyStatus 供写后图投影读取全部状态，不加行锁。
func (r *ChannelRepository) GetBatchAnyStatus(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Channel, error) {
	items := make([]Channel, 0)
	if len(ids) == 0 {
		return items, nil
	}
	if len(ids) > 100 {
		return nil, gorm.ErrInvalidData
	}
	for _, id := range ids {
		if id == uuid.Nil {
			return nil, gorm.ErrInvalidData
		}
	}
	query, err := r.query(ctx, tx)
	if err != nil {
		return nil, err
	}
	err = query.Where("id IN ?", ids).Order("id ASC").Find(&items).Error
	return items, err
}

// Get 只读本表；不可见或缺失记录返回 ErrRecordNotFound。
func (r *ChannelRepository) Get(ctx context.Context, tx *gorm.DB, id uuid.UUID) (*Channel, error) {
	if id == uuid.Nil {
		return nil, gorm.ErrInvalidData
	}
	query, err := r.query(ctx, tx)
	if err != nil {
		return nil, err
	}
	var item Channel
	if err := query.Where("id = ?", id).Where("status = ?", "active").First(&item).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

// GetBatch 空 ID 列表返回空数组，绝不退化为全表查询。
func (r *ChannelRepository) GetBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Channel, error) {
	items := make([]Channel, 0)
	if len(ids) == 0 {
		return items, nil
	}
	if err := validateIDs(ids); err != nil {
		return nil, err
	}
	query, err := r.query(ctx, tx)
	if err != nil {
		return nil, err
	}
	err = query.Where("id IN ?", ids).Where("status = ?", "active").Order("created_at DESC").Order("id DESC").Find(&items).Error
	return items, err
}

// FindActiveByNames 按名称集合查询活跃记录；空输入返回空切片。
func (r *ChannelRepository) FindActiveByNames(ctx context.Context, tx *gorm.DB, names []string) ([]Channel, error) {
	items := make([]Channel, 0)
	if len(names) == 0 {
		return items, nil
	}
	unique := make([]string, 0, len(names))
	seen := make(map[string]bool, len(names))
	for _, raw := range names {
		if strings.ContainsRune(raw, 0) {
			return nil, gorm.ErrInvalidData
		}
		name := strings.TrimSpace(raw)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		unique = append(unique, name)
	}
	if len(unique) == 0 {
		return items, nil
	}
	if len(unique) > 100 {
		return nil, gorm.ErrInvalidData
	}
	query, err := r.query(ctx, tx)
	if err != nil {
		return nil, err
	}
	err = query.Where("name IN ?", unique).Where("status = ?", "active").Order("id ASC").Find(&items).Error
	return items, err
}

// GetBatchActiveForShare 按 UUID 升序加行级共享锁并读取活跃记录，用于跨表引用并发校验。
func (r *ChannelRepository) GetBatchActiveForShare(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Channel, error) {
	items := make([]Channel, 0)
	if len(ids) == 0 {
		return items, nil
	}
	seen := make(map[uuid.UUID]bool, len(ids))
	sorted := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if id == uuid.Nil {
			return nil, gorm.ErrInvalidData
		}
		if !seen[id] {
			seen[id] = true
			sorted = append(sorted, id)
		}
	}
	if len(sorted) > 100 {
		return nil, gorm.ErrInvalidData
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].String() < sorted[j].String() })
	query, err := r.query(ctx, tx)
	if err != nil {
		return nil, err
	}
	if tx != nil {
		query = query.Clauses(clause.Locking{Strength: "SHARE"})
	}
	err = query.Where("id IN ?", sorted).Where("status = ?", "active").Order("id ASC").Find(&items).Error
	return items, err
}

// GetBatchForUpdate 按 UUID 升序加行级排他锁并读取主题记录（不限 status），用于删除编排。
func (r *ChannelRepository) GetBatchForUpdate(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Channel, error) {
	items := make([]Channel, 0)
	if len(ids) == 0 {
		return items, nil
	}
	seen := make(map[uuid.UUID]bool, len(ids))
	sorted := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if id == uuid.Nil {
			return nil, gorm.ErrInvalidData
		}
		if !seen[id] {
			seen[id] = true
			sorted = append(sorted, id)
		}
	}
	if len(sorted) > 100 {
		return nil, gorm.ErrInvalidData
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].String() < sorted[j].String() })
	query, err := r.query(ctx, tx)
	if err != nil {
		return nil, err
	}
	if tx != nil {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	err = query.Where("id IN ?", sorted).Order("id ASC").Find(&items).Error
	return items, err
}

// List 默认第 1 页、每页 20 条，上限 100，使用主键打破排序并列。
func (r *ChannelRepository) List(ctx context.Context, tx *gorm.DB, status string, page, limit int) ([]Channel, int64, error) {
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
	query, err := r.query(ctx, tx)
	if err != nil {
		return nil, 0, err
	}
	query = query.Model(&Channel{})
	if status == "" {
		status = "active"
	}
	if !validStatus(status) {
		return nil, 0, gorm.ErrInvalidData
	}
	query = query.Where("status = ?", status)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	items := make([]Channel, 0)
	err = query.Order("created_at DESC").Order("id DESC").Offset((page - 1) * limit).Limit(limit).Find(&items).Error
	return items, total, err
}

// Update 使用白名单 map，保留显式零值和 NULL；不修改主键或写入时间。
func (r *ChannelRepository) Update(ctx context.Context, tx *gorm.DB, id uuid.UUID, fields map[string]any) error {
	if id == uuid.Nil {
		return gorm.ErrInvalidData
	}
	values, err := normalizeFields(fields)
	if err != nil {
		return err
	}
	query, err := r.query(ctx, tx)
	if err != nil {
		return err
	}
	result := query.Model(&Channel{}).Where("id = ?", id).Updates(values)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// UpdateBatch 在同一个调用方事务上按固定 ID 顺序循环；未传 tx 不保证全有或全无。
func (r *ChannelRepository) UpdateBatch(ctx context.Context, tx *gorm.DB, updates map[uuid.UUID]map[string]any) error {
	if len(updates) == 0 {
		return gorm.ErrEmptySlice
	}
	if len(updates) > 100 {
		return gorm.ErrInvalidData
	}
	ids := make([]uuid.UUID, 0, len(updates))
	values := make(map[uuid.UUID]map[string]any, len(updates))
	for id, fields := range updates {
		if id == uuid.Nil {
			return gorm.ErrInvalidData
		}
		normalized, err := normalizeFields(fields)
		if err != nil {
			return err
		}
		values[id] = normalized
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
	for _, id := range ids {
		if err := r.Update(ctx, tx, id, values[id]); err != nil {
			return err
		}
	}
	return nil
}

// HardDelete 仅物理删除主题自身，不主动删除关联关系。
func (r *ChannelRepository) HardDelete(ctx context.Context, tx *gorm.DB, id uuid.UUID) error {
	if id == uuid.Nil {
		return gorm.ErrInvalidData
	}
	query, err := r.query(ctx, tx)
	if err != nil {
		return err
	}
	result := query.Where("id = ?", id).Delete(&Channel{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// HardDeleteBatch 不开启事务；缺失 ID 返回未找到，已删除行是否回滚由调用方决定。
func (r *ChannelRepository) HardDeleteBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return gorm.ErrEmptySlice
	}
	if err := validateIDs(ids); err != nil {
		return err
	}
	query, err := r.query(ctx, tx)
	if err != nil {
		return err
	}
	result := query.Where("id IN ?", ids).Delete(&Channel{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != int64(len(ids)) {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// Delete 软删除只改变本表状态，不修改端点或传播状态。
func (r *ChannelRepository) Delete(ctx context.Context, tx *gorm.DB, id uuid.UUID) error {
	if id == uuid.Nil {
		return gorm.ErrInvalidData
	}
	query, err := r.query(ctx, tx)
	if err != nil {
		return err
	}
	result := query.Model(&Channel{}).Where("id = ?", id).Update("status", "deleted")
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// DeleteBatch 拒绝空列表；缺失任一行时返回未找到，已写入部分由调用方决定是否回滚。
func (r *ChannelRepository) DeleteBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return gorm.ErrEmptySlice
	}
	if err := validateIDs(ids); err != nil {
		return err
	}
	query, err := r.query(ctx, tx)
	if err != nil {
		return err
	}
	result := query.Model(&Channel{}).Where("id IN ?", ids).Update("status", "deleted")
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != int64(len(ids)) {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func validateIDs(ids []uuid.UUID) error {
	if len(ids) > 100 {
		return gorm.ErrInvalidData
	}
	seen := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		if id == uuid.Nil || seen[id] {
			return gorm.ErrInvalidData
		}
		seen[id] = true
	}
	return nil
}
