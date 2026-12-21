package channel

import (
	"context"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// ChannelService 提供本表 CRUD；不访问其他表或存储，事务由上层用例编排。
type ChannelService struct{ repo *ChannelRepository }

func NewChannelService(repo *ChannelRepository) *ChannelService { return &ChannelService{repo: repo} }

func (s *ChannelService) Create(ctx context.Context, tx *gorm.DB, item *Channel) error {
	if err := prepareCreate(item); err != nil {
		return err
	}
	return s.repo.Create(ctx, tx, item)
}

func (s *ChannelService) CreateBatch(ctx context.Context, tx *gorm.DB, items []Channel) error {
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

func (s *ChannelService) GetBatchAnyStatus(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Channel, error) {
	return s.repo.GetBatchAnyStatus(ctx, tx, ids)
}

func (s *ChannelService) Get(ctx context.Context, tx *gorm.DB, id uuid.UUID) (*Channel, error) {
	return s.repo.Get(ctx, tx, id)
}

func (s *ChannelService) GetBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Channel, error) {
	return s.repo.GetBatch(ctx, tx, ids)
}

func (s *ChannelService) FindActiveByNames(ctx context.Context, tx *gorm.DB, names []string) ([]Channel, error) {
	return s.repo.FindActiveByNames(ctx, tx, names)
}

func (s *ChannelService) GetBatchActiveForShare(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Channel, error) {
	return s.repo.GetBatchActiveForShare(ctx, tx, ids)
}

func (s *ChannelService) GetBatchForUpdate(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Channel, error) {
	return s.repo.GetBatchForUpdate(ctx, tx, ids)
}

func (s *ChannelService) List(ctx context.Context, tx *gorm.DB, status string, page, limit int) ([]Channel, int64, error) {
	return s.repo.List(ctx, tx, status, page, limit)
}

// Update 的字段白名单及值校验由 repository 统一执行。
func (s *ChannelService) Update(ctx context.Context, tx *gorm.DB, id uuid.UUID, fields map[string]any) error {
	return s.repo.Update(ctx, tx, id, fields)
}

// UpdateBatch 不自行创建事务；tx 为 nil 时不保证整个批次全有或全无。
func (s *ChannelService) UpdateBatch(ctx context.Context, tx *gorm.DB, updates map[uuid.UUID]map[string]any) error {
	return s.repo.UpdateBatch(ctx, tx, updates)
}

// HardDelete 仅物理删除主题自身，事务和跨表一致性由调用方负责。
func (s *ChannelService) HardDelete(ctx context.Context, tx *gorm.DB, id uuid.UUID) error {
	return s.repo.HardDelete(ctx, tx, id)
}

func (s *ChannelService) HardDeleteBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) error {
	return s.repo.HardDeleteBatch(ctx, tx, ids)
}

// Delete 软删除只改变本表状态，不修改端点或传播状态。
func (s *ChannelService) Delete(ctx context.Context, tx *gorm.DB, id uuid.UUID) error {
	return s.repo.Delete(ctx, tx, id)
}

// DeleteBatch 只处理给定 ID，不扩散到关系端点；回滚由调用方控制。
func (s *ChannelService) DeleteBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) error {
	return s.repo.DeleteBatch(ctx, tx, ids)
}
