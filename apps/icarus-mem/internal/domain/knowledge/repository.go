package knowledge

import (
	"context"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"gorm.io/gorm"
)

// KnowledgeRepository 仅访问本表，连接由构造函数注入，事务始终由调用方管理。
type KnowledgeRepository struct{ db *gorm.DB }

func NewKnowledgeRepository(db *gorm.DB) *KnowledgeRepository { return &KnowledgeRepository{db: db} }

// query 优先使用传入事务；禁用隐式写事务，不开启、提交或回滚事务。
func (r *KnowledgeRepository) query(ctx context.Context, tx *gorm.DB) (*gorm.DB, error) {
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
func (r *KnowledgeRepository) Create(ctx context.Context, tx *gorm.DB, item *Knowledge) error {
	if err := normalizeCreate(item); err != nil {
		return err
	}
	if item.MemoryID == uuid.Nil {
		return gorm.ErrInvalidData
	}
	query, err := r.query(ctx, tx)
	if err != nil {
		return err
	}
	return query.Create(item).Error
}

// CreateBatch 单次最多 100 行，不在本层开启事务。
func (r *KnowledgeRepository) CreateBatch(ctx context.Context, tx *gorm.DB, items []Knowledge) error {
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
		if item.MemoryID == uuid.Nil || seen[item.MemoryID] {
			return gorm.ErrInvalidData
		}
		seen[item.MemoryID] = true
	}
	query, err := r.query(ctx, tx)
	if err != nil {
		return err
	}
	return query.CreateInBatches(&items, 100).Error
}

// Get 只读本表；不可见或缺失记录返回 ErrRecordNotFound。
func (r *KnowledgeRepository) Get(ctx context.Context, tx *gorm.DB, id uuid.UUID) (*Knowledge, error) {
	if id == uuid.Nil {
		return nil, gorm.ErrInvalidData
	}
	query, err := r.query(ctx, tx)
	if err != nil {
		return nil, err
	}
	var item Knowledge
	if err := query.Where("memory_id = ?", id).First(&item).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

// GetBatch 空 ID 列表返回空数组，绝不退化为全表查询。
func (r *KnowledgeRepository) GetBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Knowledge, error) {
	items := make([]Knowledge, 0)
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
	err = query.Where("memory_id IN ?", ids).Order("memory_id DESC").Find(&items).Error
	return items, err
}

// List 默认第 1 页、每页 20 条，上限 100，使用主键打破排序并列。
func (r *KnowledgeRepository) List(ctx context.Context, tx *gorm.DB, page, limit int) ([]Knowledge, int64, error) {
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
	query = query.Model(&Knowledge{})

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	items := make([]Knowledge, 0)
	err = query.Order("memory_id DESC").Offset((page - 1) * limit).Limit(limit).Find(&items).Error
	return items, total, err
}

// Update 使用白名单 map，保留显式零值和 NULL；不修改主键或写入时间。
func (r *KnowledgeRepository) Update(ctx context.Context, tx *gorm.DB, id uuid.UUID, fields map[string]any) error {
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
	result := query.Model(&Knowledge{}).Where("memory_id = ?", id).Updates(values)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// UpdateBatch 在同一个调用方事务上按固定 ID 顺序循环；未传 tx 不保证全有或全无。
func (r *KnowledgeRepository) UpdateBatch(ctx context.Context, tx *gorm.DB, updates map[uuid.UUID]map[string]any) error {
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

// Delete 硬删除仅移除本表登记行，不删除文件、Git、memory 或 link。
func (r *KnowledgeRepository) Delete(ctx context.Context, tx *gorm.DB, id uuid.UUID) error {
	if id == uuid.Nil {
		return gorm.ErrInvalidData
	}
	query, err := r.query(ctx, tx)
	if err != nil {
		return err
	}
	result := query.Where("memory_id = ?", id).Delete(&Knowledge{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// DeleteBatch 拒绝空列表；缺失任一行时返回未找到，已写入部分由调用方决定是否回滚。
func (r *KnowledgeRepository) DeleteBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) error {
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
	result := query.Where("memory_id IN ?", ids).Delete(&Knowledge{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != int64(len(ids)) {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// SearchMemoryIDs 按词元和/或标签过滤知识登记条目，返回 memory_id 列表。
func (r *KnowledgeRepository) SearchMemoryIDs(ctx context.Context, tx *gorm.DB, tokens []string, tags []string, limit int) ([]uuid.UUID, error) {
	return r.SearchMemoryIDsPage(ctx, tx, tokens, tags, nil, uuid.Nil, limit)
}

func (r *KnowledgeRepository) SearchMemoryIDsPage(ctx context.Context, tx *gorm.DB, tokens []string, tags []string, allowedIDs []uuid.UUID, beforeID uuid.UUID, limit int) ([]uuid.UUID, error) {
	if len(tokens) == 0 && len(tags) == 0 {
		return []uuid.UUID{}, nil
	}
	q, err := r.query(ctx, tx)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	q = q.Model(&Knowledge{})
	if len(allowedIDs) > 0 {
		q = q.Where("memory_id IN ?", allowedIDs)
	}
	if beforeID != uuid.Nil {
		q = q.Where("memory_id < ?", beforeID)
	}
	if len(tags) > 0 {
		q = q.Where("tags && ?", pq.StringArray(tags))
	}
	if len(tokens) > 0 {
		orGroup := q.Session(&gorm.Session{NewDB: true})
		added := 0
		for _, raw := range tokens {
			tok := strings.TrimSpace(raw)
			if tok == "" {
				continue
			}
			pat := "%" + escapeILIKE(tok) + "%"
			cond := `title ILIKE ? ESCAPE '\' OR description ILIKE ? ESCAPE '\' OR array_to_string(tags, ' ') ILIKE ? ESCAPE '\'`
			if added == 0 {
				orGroup = orGroup.Where(cond, pat, pat, pat)
			} else {
				orGroup = orGroup.Or(cond, pat, pat, pat)
			}
			added++
		}
		if added > 0 {
			q = q.Where(orGroup)
		} else if len(tags) == 0 {
			return []uuid.UUID{}, nil
		}
	}
	var ids []uuid.UUID
	err = q.Order("memory_id DESC").Limit(limit).Pluck("memory_id", &ids).Error
	return ids, err
}

func escapeILIKE(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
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
