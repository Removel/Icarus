package memory

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// MemoryService 仅提供主表能力，不调用副表或管理跨表事务。
// 每个方法显式接收 tx；传 nil 使用普通连接，传 tx 参与上层编排事务。
type MemoryService struct {
	repo *MemoryRepository
}

func NewMemoryService(repo *MemoryRepository) *MemoryService {
	return &MemoryService{repo: repo}
}

// Create 生成 UUIDv7 并创建主表元数据，不代表已创建包含副表的完整记忆。
func (s *MemoryService) Create(ctx context.Context, tx *gorm.DB, item *Memory) error {
	if err := prepareCreate(item); err != nil {
		return err
	}
	return s.repo.Create(ctx, tx, item)
}

// CreateBatch 生成的 ID 写回原切片，供编排层写入对应副表。
func (s *MemoryService) CreateBatch(ctx context.Context, tx *gorm.DB, items []Memory) error {
	if len(items) == 0 {
		return gorm.ErrEmptySlice
	}
	for i := range items {
		if err := prepareCreate(&items[i]); err != nil {
			return err
		}
	}
	return s.repo.CreateBatch(ctx, tx, items)
}

func (s *MemoryService) GetBatchAnyStatus(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Memory, error) {
	return s.repo.GetBatchAnyStatus(ctx, tx, ids)
}

func (s *MemoryService) Get(ctx context.Context, tx *gorm.DB, id uuid.UUID) (*Memory, error) {
	return s.repo.Get(ctx, tx, id)
}

func (s *MemoryService) GetBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Memory, error) {
	return s.repo.GetBatch(ctx, tx, ids)
}

func (s *MemoryService) GetBatchActiveForShare(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Memory, error) {
	return s.repo.GetBatchActiveForShare(ctx, tx, ids)
}

func (s *MemoryService) GetBatchForUpdate(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Memory, error) {
	return s.repo.GetBatchForUpdate(ctx, tx, ids)
}

func (s *MemoryService) FindDecayCandidatesForUpdate(ctx context.Context, tx *gorm.DB, ids []uuid.UUID, limit int) ([]Memory, error) {
	return s.repo.FindDecayCandidatesForUpdate(ctx, tx, ids, limit)
}

func (s *MemoryService) GetBatchByStatuses(ctx context.Context, tx *gorm.DB, ids []uuid.UUID, statuses []string) ([]Memory, error) {
	return s.repo.GetBatchByStatuses(ctx, tx, ids, statuses)
}

func (s *MemoryService) SearchCandidates(ctx context.Context, tx *gorm.DB, filter CandidateFilter) ([]Memory, error) {
	return s.repo.SearchCandidates(ctx, tx, filter)
}

func (s *MemoryService) List(ctx context.Context, tx *gorm.DB, kind, status, tier string, page, limit int) ([]Memory, int64, error) {
	return s.repo.List(ctx, tx, kind, status, tier, page, limit)
}

func (s *MemoryService) Update(ctx context.Context, tx *gorm.DB, id uuid.UUID, fields map[string]any) error {
	return s.repo.Update(ctx, tx, id, fields)
}

// UpdateBatch 是否整批回滚取决于调用方是否传入事务。
func (s *MemoryService) UpdateBatch(ctx context.Context, tx *gorm.DB, updates map[uuid.UUID]map[string]any) error {
	return s.repo.UpdateBatch(ctx, tx, updates)
}

// HardDelete 仅物理删除主表，事务和跨表一致性由调用方负责。
func (s *MemoryService) HardDelete(ctx context.Context, tx *gorm.DB, id uuid.UUID) error {
	return s.repo.HardDelete(ctx, tx, id)
}

func (s *MemoryService) HardDeleteBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) error {
	return s.repo.HardDeleteBatch(ctx, tx, ids)
}

func (s *MemoryService) Delete(ctx context.Context, tx *gorm.DB, id uuid.UUID) error {
	return s.repo.Delete(ctx, tx, id)
}

func (s *MemoryService) DeleteBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) error {
	return s.repo.DeleteBatch(ctx, tx, ids)
}

func prepareCreate(item *Memory) error {
	if item == nil {
		return gorm.ErrInvalidData
	}
	if item.ID == uuid.Nil {
		id, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("生成记忆 UUIDv7: %w", err)
		}
		item.ID = id
	} else if item.ID.Version() != 7 {
		return fmt.Errorf("%w: 记忆 ID 必须是 UUIDv7", gorm.ErrInvalidData)
	}
	return nil
}
