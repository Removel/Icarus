package link

import (
	"context"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// LinkService 提供本表 CRUD；不访问其他表或存储，事务由上层用例编排。
type LinkService struct{ repo *LinkRepository }

func NewLinkService(repo *LinkRepository) *LinkService { return &LinkService{repo: repo} }

func (s *LinkService) Create(ctx context.Context, tx *gorm.DB, item *Link) error {
	if err := prepareCreate(item); err != nil {
		return err
	}
	return s.repo.Create(ctx, tx, item)
}

func (s *LinkService) CreateBatch(ctx context.Context, tx *gorm.DB, items []Link) error {
	if len(items) == 0 {
		return gorm.ErrEmptySlice
	}
	if len(items) > 100 {
		return gorm.ErrInvalidData
	}
	for i := range items {
		if err := prepareCreate(&items[i]); err != nil {
			return err
		}
	}
	return s.repo.CreateBatch(ctx, tx, items)
}

func (s *LinkService) GetBatchAnyStatus(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Link, error) {
	return s.repo.GetBatchAnyStatus(ctx, tx, ids)
}

func (s *LinkService) Get(ctx context.Context, tx *gorm.DB, id uuid.UUID) (*Link, error) {
	return s.repo.Get(ctx, tx, id)
}

func (s *LinkService) GetBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Link, error) {
	return s.repo.GetBatch(ctx, tx, ids)
}

func (s *LinkService) GetBatchForUpdate(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Link, error) {
	return s.repo.GetBatchForUpdate(ctx, tx, ids)
}

func (s *LinkService) FindIncidentForUpdate(ctx context.Context, tx *gorm.DB, endpointKind string, endpointIDs []uuid.UUID, includeDeleted bool) ([]Link, error) {
	return s.repo.FindIncidentForUpdate(ctx, tx, endpointKind, endpointIDs, includeDeleted)
}

func (s *LinkService) ChannelMembers(ctx context.Context, tx *gorm.DB, id uuid.UUID) (*gorm.DB, error) {
	return s.repo.ChannelMembers(ctx, tx, id)
}

func (s *LinkService) FindActiveIncident(ctx context.Context, tx *gorm.DB, endpointKind string, endpointIDs []uuid.UUID, categories []string, direction string) ([]Link, error) {
	return s.repo.FindActiveIncident(ctx, tx, endpointKind, endpointIDs, categories, direction)
}

func (s *LinkService) FindActiveDuplicates(ctx context.Context, tx *gorm.DB, keys []LinkKey) ([]Link, error) {
	return s.repo.FindActiveDuplicates(ctx, tx, keys)
}

func (s *LinkService) List(ctx context.Context, tx *gorm.DB, status string, page, limit int) ([]Link, int64, error) {
	return s.repo.List(ctx, tx, status, page, limit)
}

// Update 的字段白名单及值校验由 repository 统一执行。
func (s *LinkService) Update(ctx context.Context, tx *gorm.DB, id uuid.UUID, fields map[string]any) error {
	return s.repo.Update(ctx, tx, id, fields)
}

// UpdateBatch 不自行创建事务；tx 为 nil 时不保证整个批次全有或全无。
func (s *LinkService) UpdateBatch(ctx context.Context, tx *gorm.DB, updates map[uuid.UUID]map[string]any) error {
	return s.repo.UpdateBatch(ctx, tx, updates)
}

// HardDelete 仅物理删除关系自身，不修改端点；事务由调用方管理。
func (s *LinkService) HardDelete(ctx context.Context, tx *gorm.DB, id uuid.UUID) error {
	return s.repo.HardDelete(ctx, tx, id)
}

func (s *LinkService) HardDeleteBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) error {
	return s.repo.HardDeleteBatch(ctx, tx, ids)
}

// Delete 软删除只改变本表状态，不修改端点或传播状态。
func (s *LinkService) Delete(ctx context.Context, tx *gorm.DB, id uuid.UUID) error {
	return s.repo.Delete(ctx, tx, id)
}

// DeleteBatch 只处理给定 ID，不扩散到关系端点；回滚由调用方控制。
func (s *LinkService) DeleteBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) error {
	return s.repo.DeleteBatch(ctx, tx, ids)
}
