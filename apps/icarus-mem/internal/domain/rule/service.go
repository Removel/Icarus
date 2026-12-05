package rule

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// RuleService 负责单表字段校验及空白条件规范化，不解释或执行条件。
type RuleService struct{ repo *RuleRepository }

func NewRuleService(repo *RuleRepository) *RuleService { return &RuleService{repo: repo} }

func normalizeCondition(value *string) *string {
	if value == nil || strings.TrimSpace(*value) == "" {
		return nil
	}
	return value
}

func normalizeModel(item *Rule) error {
	if item == nil || item.MemoryID == uuid.Nil || strings.TrimSpace(item.Content) == "" {
		return gorm.ErrInvalidData
	}
	item.Condition = normalizeCondition(item.Condition)
	return nil
}

func (s *RuleService) Create(ctx context.Context, tx *gorm.DB, item *Rule) error {
	if err := normalizeModel(item); err != nil {
		return err
	}
	return s.repo.Create(ctx, tx, item)
}

func (s *RuleService) CreateBatch(ctx context.Context, tx *gorm.DB, items []Rule) error {
	if len(items) == 0 {
		return gorm.ErrEmptySlice
	}
	for i := range items {
		if err := normalizeModel(&items[i]); err != nil {
			return err
		}
	}
	return s.repo.CreateBatch(ctx, tx, items)
}

func (s *RuleService) Get(ctx context.Context, tx *gorm.DB, id uuid.UUID) (*Rule, error) {
	return s.repo.Get(ctx, tx, id)
}

func (s *RuleService) GetBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Rule, error) {
	return s.repo.GetBatch(ctx, tx, ids)
}

func (s *RuleService) List(ctx context.Context, tx *gorm.DB, page, limit int) ([]Rule, int64, error) {
	return s.repo.List(ctx, tx, page, limit)
}

func (s *RuleService) SearchMemoryIDs(ctx context.Context, tx *gorm.DB, tokens []string, limit int) ([]uuid.UUID, error) {
	return s.repo.SearchMemoryIDs(ctx, tx, tokens, limit)
}

func (s *RuleService) SearchMemoryIDsPage(ctx context.Context, tx *gorm.DB, tokens []string, allowedIDs []uuid.UUID, beforeID uuid.UUID, limit int) ([]uuid.UUID, error) {
	return s.repo.SearchMemoryIDsPage(ctx, tx, tokens, allowedIDs, beforeID, limit)
}

func nullableString(value any) (*string, bool) {
	switch v := value.(type) {
	case nil:
		return nil, true
	case string:
		return &v, true
	case *string:
		return v, true
	default:
		return nil, false
	}
}

func normalizeFields(fields map[string]any) (map[string]any, error) {
	if !validFields(fields) {
		return nil, gorm.ErrInvalidData
	}
	values := make(map[string]any, len(fields))
	for key, value := range fields {
		if key == "content" {
			v, ok := value.(string)
			if !ok || strings.TrimSpace(v) == "" {
				return nil, gorm.ErrInvalidData
			}
			values[key] = v
			continue
		}
		v, ok := nullableString(value)
		if !ok {
			return nil, gorm.ErrInvalidData
		}
		v = normalizeCondition(v)
		if v == nil {
			values[key] = nil
		} else {
			values[key] = *v
		}
	}
	return values, nil
}

func (s *RuleService) Update(ctx context.Context, tx *gorm.DB, id uuid.UUID, fields map[string]any) error {
	values, err := normalizeFields(fields)
	if err != nil {
		return err
	}
	return s.repo.Update(ctx, tx, id, values)
}

// UpdateBatch 不启动事务；需要全有或全无时由调用方传入 tx。
func (s *RuleService) UpdateBatch(ctx context.Context, tx *gorm.DB, updates map[uuid.UUID]map[string]any) error {
	if len(updates) == 0 {
		return gorm.ErrEmptySlice
	}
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
	}
	return s.repo.UpdateBatch(ctx, tx, values)
}

func (s *RuleService) Delete(ctx context.Context, tx *gorm.DB, id uuid.UUID) error {
	return s.repo.Delete(ctx, tx, id)
}

func (s *RuleService) DeleteBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) error {
	return s.repo.DeleteBatch(ctx, tx, ids)
}
