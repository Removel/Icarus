package knowledge

import (
	"context"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// KnowledgeService 提供本表 CRUD；不访问其他表或存储，事务由上层用例编排。
type KnowledgeService struct{ repo *KnowledgeRepository }

func NewKnowledgeService(repo *KnowledgeRepository) *KnowledgeService {
	return &KnowledgeService{repo: repo}
}

func (s *KnowledgeService) Create(ctx context.Context, tx *gorm.DB, item *Knowledge) error {
	if err := normalizeCreate(item); err != nil {
		return err
	}
	return s.repo.Create(ctx, tx, item)
}

func (s *KnowledgeService) CreateBatch(ctx context.Context, tx *gorm.DB, items []Knowledge) error {
	if len(items) == 0 {
		return gorm.ErrEmptySlice
	}
	if len(items) > 100 {
		return gorm.ErrInvalidData
	}
	for i := range items {
		if err := normalizeCreate(&items[i]); err != nil {
			return err
		}
	}
	return s.repo.CreateBatch(ctx, tx, items)
}

func (s *KnowledgeService) Get(ctx context.Context, tx *gorm.DB, id uuid.UUID) (*Knowledge, error) {
	return s.repo.Get(ctx, tx, id)
}

func (s *KnowledgeService) GetBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Knowledge, error) {
	return s.repo.GetBatch(ctx, tx, ids)
}

func (s *KnowledgeService) List(ctx context.Context, tx *gorm.DB, page, limit int) ([]Knowledge, int64, error) {
	return s.repo.List(ctx, tx, page, limit)
}

func (s *KnowledgeService) SearchMemoryIDs(ctx context.Context, tx *gorm.DB, tokens []string, tags []string, limit int) ([]uuid.UUID, error) {
	return s.repo.SearchMemoryIDs(ctx, tx, tokens, tags, limit)
}

func (s *KnowledgeService) SearchMemoryIDsPage(ctx context.Context, tx *gorm.DB, tokens []string, tags []string, allowedIDs []uuid.UUID, beforeID uuid.UUID, limit int) ([]uuid.UUID, error) {
	return s.repo.SearchMemoryIDsPage(ctx, tx, tokens, tags, allowedIDs, beforeID, limit)
}

// Update 的字段白名单及值校验由 repository 统一执行。
func (s *KnowledgeService) Update(ctx context.Context, tx *gorm.DB, id uuid.UUID, fields map[string]any) error {
	return s.repo.Update(ctx, tx, id, fields)
}

// UpdateBatch 不自行创建事务；tx 为 nil 时不保证整个批次全有或全无。
func (s *KnowledgeService) UpdateBatch(ctx context.Context, tx *gorm.DB, updates map[uuid.UUID]map[string]any) error {
	return s.repo.UpdateBatch(ctx, tx, updates)
}

// Delete 硬删除仅移除本表登记行，不删除文件、Git、memory 或 link。
func (s *KnowledgeService) Delete(ctx context.Context, tx *gorm.DB, id uuid.UUID) error {
	return s.repo.Delete(ctx, tx, id)
}

// DeleteBatch 只处理给定 ID，不扩散到关系端点；回滚由调用方控制。
func (s *KnowledgeService) DeleteBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) error {
	return s.repo.DeleteBatch(ctx, tx, ids)
}
