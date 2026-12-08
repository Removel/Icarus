package memory

import (
	"context"
	"fmt"
	"sort"

	"github.com/google/uuid"
	"github.com/pgvector/pgvector-go"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// MemoryRepository 仅操作 memory 主表，不负责跨表一致性或事务编排。
type MemoryRepository struct {
	db *gorm.DB
}

func NewMemoryRepository(db *gorm.DB) *MemoryRepository {
	return &MemoryRepository{db: db}
}

// query 优先使用调用方显式传入的 tx，nil 则使用注入的普通连接。
func (r *MemoryRepository) query(ctx context.Context, tx *gorm.DB) (*gorm.DB, error) {
	connection := tx
	if connection == nil && r != nil {
		connection = r.db
	}
	if connection == nil {
		return nil, gorm.ErrInvalidDB
	}
	return connection.Session(&gorm.Session{SkipDefaultTransaction: true}).WithContext(ctx), nil
}

func (r *MemoryRepository) Create(ctx context.Context, tx *gorm.DB, item *Memory) error {
	if item == nil || item.ID == uuid.Nil {
		return gorm.ErrInvalidData
	}
	query, err := r.query(ctx, tx)
	if err != nil {
		return err
	}
	return query.Create(item).Error
}

func (r *MemoryRepository) CreateBatch(ctx context.Context, tx *gorm.DB, items []Memory) error {
	if len(items) == 0 {
		return gorm.ErrEmptySlice
	}
	for _, item := range items {
		if item.ID == uuid.Nil {
			return gorm.ErrInvalidData
		}
	}
	query, err := r.query(ctx, tx)
	if err != nil {
		return err
	}
	return query.CreateInBatches(&items, 100).Error
}

// GetBatchAnyStatus 供写后图投影读取全部状态，不加行锁。
func (r *MemoryRepository) GetBatchAnyStatus(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Memory, error) {
	items := make([]Memory, 0)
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

// Get 默认仅返回 active 元数据。
func (r *MemoryRepository) Get(ctx context.Context, tx *gorm.DB, id uuid.UUID) (*Memory, error) {
	query, err := r.query(ctx, tx)
	if err != nil {
		return nil, err
	}
	var item Memory
	if err := query.Where("id = ? AND status = ?", id, "active").First(&item).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

// GetBatch 不包含缺失或不可见的 ID；空列表返回空数组而非全表数据。
func (r *MemoryRepository) GetBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Memory, error) {
	items := make([]Memory, 0)
	if len(ids) == 0 {
		return items, nil
	}
	query, err := r.query(ctx, tx)
	if err != nil {
		return nil, err
	}
	err = query.Where("id IN ? AND status = ?", ids, "active").
		Order("created_at DESC").Order("id DESC").Find(&items).Error
	return items, err
}

// GetBatchActiveForShare 按 UUID 升序加行级共享锁并读取活跃记忆元数据，用于关系端点防并发失效校验。
func (r *MemoryRepository) GetBatchActiveForShare(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Memory, error) {
	items := make([]Memory, 0)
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
	err = query.Where("id IN ? AND status = ?", sorted, "active").Order("id ASC").Find(&items).Error
	return items, err
}

// GetBatchForUpdate 按 UUID 升序加行级排他锁并读取记忆元数据（不限 status），用于删除编排防并发悬空边与乱序死锁。
func (r *MemoryRepository) GetBatchForUpdate(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Memory, error) {
	items := make([]Memory, 0)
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

// FindDecayCandidatesForUpdate 锁定待评估时间衰减的活跃记忆；指定 ids 时按 UUID 升序加 FOR UPDATE，否则按最久未使用顺序加 FOR UPDATE SKIP LOCKED。
func (r *MemoryRepository) FindDecayCandidatesForUpdate(ctx context.Context, tx *gorm.DB, ids []uuid.UUID, limit int) ([]Memory, error) {
	items := make([]Memory, 0)
	query, err := r.query(ctx, tx)
	if err != nil {
		return nil, err
	}
	if len(ids) > 0 {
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
		if tx != nil {
			query = query.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		err = query.Where("status = ? AND decay_days IS NOT NULL AND id IN ?", "active", sorted).
			Order("id ASC").Find(&items).Error
		return items, err
	}
	if limit < 1 || limit > 100 {
		return nil, gorm.ErrInvalidData
	}
	if tx != nil {
		query = query.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"})
	}
	err = query.Where("status = ? AND decay_days IS NOT NULL", "active").
		Order("COALESCE(last_used_at, created_at) ASC").Order("id ASC").
		Limit(limit).Find(&items).Error
	return items, err
}

// CandidateFilter 描述记忆只读候选初筛条件。
type CandidateFilter struct {
	IDs            []uuid.UUID
	Kinds          []string
	Tiers          []string
	Statuses       []string
	QueryEmbedding *pgvector.Vector
	OrderByVector  bool
	Limit          int
}

func validMemoryStatus(s string) bool {
	return s == "active" || s == "archived" || s == "deleted"
}

// GetBatchByStatuses 按指定状态集合只读批量获取记忆元数据（上限 100，不加锁）。
func (r *MemoryRepository) GetBatchByStatuses(ctx context.Context, tx *gorm.DB, ids []uuid.UUID, statuses []string) ([]Memory, error) {
	items := make([]Memory, 0)
	if len(ids) == 0 {
		return items, nil
	}
	if len(statuses) == 0 {
		return nil, gorm.ErrInvalidData
	}
	for _, st := range statuses {
		if !validMemoryStatus(st) {
			return nil, gorm.ErrInvalidData
		}
	}
	seen := make(map[uuid.UUID]bool, len(ids))
	unique := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if id == uuid.Nil {
			return nil, gorm.ErrInvalidData
		}
		if !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}
	if len(unique) > 100 {
		return nil, gorm.ErrInvalidData
	}
	query, err := r.query(ctx, tx)
	if err != nil {
		return nil, err
	}
	err = query.Where("id IN ? AND status IN ?", unique, statuses).Order("id ASC").Find(&items).Error
	return items, err
}

// SearchCandidates 按过滤条件初筛候选记忆；OrderByVector=true 且有向量时按维度一致的余弦距离排序。
func (r *MemoryRepository) SearchCandidates(ctx context.Context, tx *gorm.DB, filter CandidateFilter) ([]Memory, error) {
	statuses := filter.Statuses
	if len(statuses) == 0 {
		statuses = []string{"active"}
	}
	for _, st := range statuses {
		if !validMemoryStatus(st) {
			return nil, gorm.ErrInvalidData
		}
	}
	for _, k := range filter.Kinds {
		switch k {
		case "event", "rule", "entity", "knowledge":
		default:
			return nil, gorm.ErrInvalidData
		}
	}
	for _, t := range filter.Tiers {
		switch t {
		case "short", "mid", "long":
		default:
			return nil, gorm.ErrInvalidData
		}
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 200
	}
	if limit > 500 {
		limit = 500
	}

	query, err := r.query(ctx, tx)
	if err != nil {
		return nil, err
	}
	query = query.Where("status IN ?", statuses)
	if len(filter.IDs) > 0 {
		for _, id := range filter.IDs {
			if id == uuid.Nil {
				return nil, gorm.ErrInvalidData
			}
		}
		query = query.Where("id IN ?", filter.IDs)
	}
	if len(filter.Kinds) > 0 {
		query = query.Where("kind IN ?", filter.Kinds)
	}
	if len(filter.Tiers) > 0 {
		query = query.Where("tier IN ?", filter.Tiers)
	}
	if filter.OrderByVector && filter.QueryEmbedding != nil {
		dims := len(filter.QueryEmbedding.Slice())
		if dims == 0 {
			return nil, gorm.ErrInvalidData
		}
		query = query.Where("embedding IS NOT NULL AND vector_dims(embedding) = ?", dims).
			Order(clause.OrderBy{Expression: clause.Expr{SQL: "embedding <=> ? ASC", Vars: []any{*filter.QueryEmbedding}}})
	} else {
		query = query.Order("importance DESC").Order("created_at DESC").Order("id DESC")
	}
	items := make([]Memory, 0)
	err = query.Limit(limit).Find(&items).Error
	return items, err
}

// List 默认第 1 页、每页 20 条，上限 100；状态为空时仅查询 active。
func (r *MemoryRepository) List(ctx context.Context, tx *gorm.DB, kind, status, tier string, page, limit int) ([]Memory, int64, error) {
	if status == "" {
		status = "active"
	}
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
	query = query.Model(&Memory{}).Where("status = ?", status)
	if kind != "" {
		query = query.Where("kind = ?", kind)
	}
	if tier != "" {
		query = query.Where("tier = ?", tier)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	items := make([]Memory, 0)
	err = query.Order("created_at DESC").Order("id DESC").
		Offset((page - 1) * limit).Limit(limit).Find(&items).Error
	return items, total, err
}

// Update 使用 map 保留零值和 NULL，不允许修改身份、类型或创建时间。
func (r *MemoryRepository) Update(ctx context.Context, tx *gorm.DB, id uuid.UUID, fields map[string]any) error {
	if id == uuid.Nil || len(fields) == 0 {
		return gorm.ErrInvalidData
	}
	values := make(map[string]any, len(fields))
	for column, value := range fields {
		switch column {
		case "status", "tier", "importance", "source_trust", "source", "source_ref",
			"decay_days", "last_used_at", "use_count", "embedding":
			values[column] = value
		default:
			return fmt.Errorf("%w: 不支持更新字段 %s", gorm.ErrInvalidData, column)
		}
	}
	query, err := r.query(ctx, tx)
	if err != nil {
		return err
	}
	result := query.Model(&Memory{}).Where("id = ?", id).Updates(values)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// UpdateBatch 不自行开启事务；需要整批回滚时必须由编排层传入 tx。
// tx 为 nil 时，中途失败可能已完成部分更新。
func (r *MemoryRepository) UpdateBatch(ctx context.Context, tx *gorm.DB, updates map[uuid.UUID]map[string]any) error {
	if len(updates) == 0 {
		return gorm.ErrEmptySlice
	}
	ids := make([]uuid.UUID, 0, len(updates))
	for id := range updates {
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

// HardDelete 仅物理删除主表行，不主动删除副表或关联关系。
func (r *MemoryRepository) HardDelete(ctx context.Context, tx *gorm.DB, id uuid.UUID) error {
	if id == uuid.Nil {
		return gorm.ErrInvalidData
	}
	query, err := r.query(ctx, tx)
	if err != nil {
		return err
	}
	result := query.Where("id = ?", id).Delete(&Memory{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// HardDeleteBatch 不开启事务；缺失 ID 返回未找到，已删除行是否回滚由调用方决定。
func (r *MemoryRepository) HardDeleteBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return gorm.ErrEmptySlice
	}
	unique := make(map[uuid.UUID]struct{}, len(ids))
	for _, id := range ids {
		if id == uuid.Nil {
			return gorm.ErrInvalidData
		}
		unique[id] = struct{}{}
	}
	query, err := r.query(ctx, tx)
	if err != nil {
		return err
	}
	result := query.Where("id IN ?", ids).Delete(&Memory{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != int64(len(unique)) {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// Delete 仅软删除主表，不修改副表或关联关系。
func (r *MemoryRepository) Delete(ctx context.Context, tx *gorm.DB, id uuid.UUID) error {
	return r.Update(ctx, tx, id, map[string]any{"status": "deleted"})
}

// DeleteBatch 不开启事务；若有缺失 ID，返回错误，由外层决定是否回滚。
// 未传 tx 时，错误不代表匹配的记录未被修改。
func (r *MemoryRepository) DeleteBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return gorm.ErrEmptySlice
	}
	unique := make(map[uuid.UUID]struct{}, len(ids))
	for _, id := range ids {
		if id == uuid.Nil {
			return gorm.ErrInvalidData
		}
		unique[id] = struct{}{}
	}
	query, err := r.query(ctx, tx)
	if err != nil {
		return err
	}
	result := query.Model(&Memory{}).Where("id IN ?", ids).Update("status", "deleted")
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != int64(len(unique)) {
		return gorm.ErrRecordNotFound
	}
	return nil
}
