package link

import (
	"context"
	"sort"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// LinkRepository 仅访问本表，连接由构造函数注入，事务始终由调用方管理。
type LinkRepository struct{ db *gorm.DB }

func NewLinkRepository(db *gorm.DB) *LinkRepository { return &LinkRepository{db: db} }

// query 优先使用传入事务；禁用隐式写事务，不开启、提交或回滚事务。
func (r *LinkRepository) query(ctx context.Context, tx *gorm.DB) (*gorm.DB, error) {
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
func (r *LinkRepository) Create(ctx context.Context, tx *gorm.DB, item *Link) error {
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
func (r *LinkRepository) CreateBatch(ctx context.Context, tx *gorm.DB, items []Link) error {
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

// Get 只读本表；不可见或缺失记录返回 ErrRecordNotFound。
func (r *LinkRepository) Get(ctx context.Context, tx *gorm.DB, id uuid.UUID) (*Link, error) {
	if id == uuid.Nil {
		return nil, gorm.ErrInvalidData
	}
	query, err := r.query(ctx, tx)
	if err != nil {
		return nil, err
	}
	var item Link
	if err := query.Where("id = ?", id).Where("status = ?", "active").First(&item).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

// GetBatch 空 ID 列表返回空数组，绝不退化为全表查询。
func (r *LinkRepository) GetBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Link, error) {
	items := make([]Link, 0)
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

// List 默认第 1 页、每页 20 条，上限 100，使用主键打破排序并列。
func (r *LinkRepository) List(ctx context.Context, tx *gorm.DB, status string, page, limit int) ([]Link, int64, error) {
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
	query = query.Model(&Link{})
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
	items := make([]Link, 0)
	err = query.Order("created_at DESC").Order("id DESC").Offset((page - 1) * limit).Limit(limit).Find(&items).Error
	return items, total, err
}

// Update 使用白名单 map，保留显式零值和 NULL；不修改主键或写入时间。
func (r *LinkRepository) Update(ctx context.Context, tx *gorm.DB, id uuid.UUID, fields map[string]any) error {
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
	result := query.Model(&Link{}).Where("id = ?", id).Updates(values)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// UpdateBatch 在同一个调用方事务上按固定 ID 顺序循环；未传 tx 不保证全有或全无。
func (r *LinkRepository) UpdateBatch(ctx context.Context, tx *gorm.DB, updates map[uuid.UUID]map[string]any) error {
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

// HardDelete 仅物理删除关系自身，不修改或删除端点。
func (r *LinkRepository) HardDelete(ctx context.Context, tx *gorm.DB, id uuid.UUID) error {
	if id == uuid.Nil {
		return gorm.ErrInvalidData
	}
	query, err := r.query(ctx, tx)
	if err != nil {
		return err
	}
	result := query.Where("id = ?", id).Delete(&Link{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// HardDeleteBatch 不开启事务；缺失 ID 返回未找到，已删除行是否回滚由调用方决定。
func (r *LinkRepository) HardDeleteBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) error {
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
	result := query.Where("id IN ?", ids).Delete(&Link{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != int64(len(ids)) {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// Delete 软删除只改变本表状态，不修改端点或传播状态。
func (r *LinkRepository) Delete(ctx context.Context, tx *gorm.DB, id uuid.UUID) error {
	if id == uuid.Nil {
		return gorm.ErrInvalidData
	}
	query, err := r.query(ctx, tx)
	if err != nil {
		return err
	}
	result := query.Model(&Link{}).Where("id = ?", id).Update("status", "deleted")
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// DeleteBatch 拒绝空列表；缺失任一行时返回未找到，已写入部分由调用方决定是否回滚。
func (r *LinkRepository) DeleteBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) error {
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
	result := query.Model(&Link{}).Where("id IN ?", ids).Update("status", "deleted")
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != int64(len(ids)) {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// LinkKey 用于唯一标识一组有向语义关系五元组。
type LinkKey struct {
	FromKind string
	FromRef  uuid.UUID
	ToKind   string
	ToRef    uuid.UUID
	Category string
}

// FindActiveDuplicates 批量查询已存在的活跃关系记录；空输入返回空切片。
func (r *LinkRepository) FindActiveDuplicates(ctx context.Context, tx *gorm.DB, keys []LinkKey) ([]Link, error) {
	items := make([]Link, 0)
	if len(keys) == 0 {
		return items, nil
	}
	if len(keys) > 100 {
		return nil, gorm.ErrInvalidData
	}
	seen := make(map[LinkKey]bool, len(keys))
	unique := make([]LinkKey, 0, len(keys))
	for _, k := range keys {
		if (k.FromKind != "memory" && k.FromKind != "channel") ||
			(k.ToKind != "memory" && k.ToKind != "channel") ||
			k.FromRef == uuid.Nil || k.ToRef == uuid.Nil {
			return nil, gorm.ErrInvalidData
		}
		switch k.Category {
		case "related", "identity", "attribute", "evolution", "membership":
		default:
			return nil, gorm.ErrInvalidData
		}
		if !seen[k] {
			seen[k] = true
			unique = append(unique, k)
		}
	}

	query, err := r.query(ctx, tx)
	if err != nil {
		return nil, err
	}
	orGroup := query.Session(&gorm.Session{NewDB: true})
	for i, k := range unique {
		cond := "from_kind = ? AND from_ref = ? AND to_kind = ? AND to_ref = ? AND category = ?"
		if i == 0 {
			orGroup = orGroup.Where(cond, k.FromKind, k.FromRef, k.ToKind, k.ToRef, k.Category)
		} else {
			orGroup = orGroup.Or(cond, k.FromKind, k.FromRef, k.ToKind, k.ToRef, k.Category)
		}
	}
	err = query.Where("status = ?", "active").Where(orGroup).Order("id ASC").Find(&items).Error
	return items, err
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
