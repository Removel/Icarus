package event

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"gorm.io/gorm"
)

// EventService 负责字段校验，不连接主表、不解释主表状态。
type EventService struct{ repo *EventRepository }

func NewEventService(repo *EventRepository) *EventService { return &EventService{repo: repo} }

// ValidateTimeRange 使用驱动原生 codec 校验范围文本与时间戳，供单表和编排层复用。
// PostgreSQL 的规范化、特殊无穷边界及最终非空范围约束仍由数据库保证。
func ValidateTimeRange(value *string) error {
	if value == nil {
		return nil
	}
	// pgx 文本 codec 读取服务端输出格式（空格分隔），PG 输入也接受 ISO 的 T 分隔。
	// 仅规范化校验副本，不改变写入方提供的范围、时区偏移或开闭边界。
	text := strings.ReplaceAll(*value, "T", " ")
	var parsed pgtype.Range[pgtype.Timestamptz]
	if err := pgtype.NewMap().Scan(pgtype.TstzrangeOID, pgtype.TextFormatCode, []byte(text), &parsed); err != nil {
		return fmt.Errorf("time_range 格式无效，需要绝对时间的 PostgreSQL 范围文本: %w", gorm.ErrInvalidData)
	}
	if !parsed.Valid || parsed.LowerType == pgtype.Empty || parsed.UpperType == pgtype.Empty {
		return fmt.Errorf("time_range 不允许空范围: %w", gorm.ErrInvalidData)
	}
	if parsed.LowerType != pgtype.Unbounded && parsed.UpperType != pgtype.Unbounded &&
		parsed.Lower.InfinityModifier == pgtype.Finite && parsed.Upper.InfinityModifier == pgtype.Finite {
		if parsed.Lower.Time.After(parsed.Upper.Time) || (parsed.Lower.Time.Equal(parsed.Upper.Time) &&
			(parsed.LowerType != pgtype.Inclusive || parsed.UpperType != pgtype.Inclusive)) {
			return fmt.Errorf("time_range 起点不得晚于终点；同一时刻须使用闭区间以避免空范围: %w", gorm.ErrInvalidData)
		}
	}
	return nil
}

func validateModel(item *Event) error {
	if item == nil || item.MemoryID == uuid.Nil || strings.TrimSpace(item.Content) == "" {
		return gorm.ErrInvalidData
	}
	return ValidateTimeRange(item.TimeRange)
}

func (s *EventService) Create(ctx context.Context, tx *gorm.DB, item *Event) error {
	if err := validateModel(item); err != nil {
		return err
	}
	return s.repo.Create(ctx, tx, item)
}

func (s *EventService) CreateBatch(ctx context.Context, tx *gorm.DB, items []Event) error {
	if len(items) == 0 {
		return gorm.ErrEmptySlice
	}
	for i := range items {
		if err := validateModel(&items[i]); err != nil {
			return err
		}
	}
	return s.repo.CreateBatch(ctx, tx, items)
}

func (s *EventService) Get(ctx context.Context, tx *gorm.DB, id uuid.UUID) (*Event, error) {
	return s.repo.Get(ctx, tx, id)
}

func (s *EventService) GetBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Event, error) {
	return s.repo.GetBatch(ctx, tx, ids)
}

func (s *EventService) List(ctx context.Context, tx *gorm.DB, page, limit int) ([]Event, int64, error) {
	return s.repo.List(ctx, tx, page, limit)
}

func (s *EventService) SearchMemoryIDs(ctx context.Context, tx *gorm.DB, tokens []string, limit int) ([]uuid.UUID, error) {
	return s.repo.SearchMemoryIDs(ctx, tx, tokens, limit)
}

func (s *EventService) SearchMemoryIDsPage(ctx context.Context, tx *gorm.DB, tokens []string, allowedIDs []uuid.UUID, beforeID uuid.UUID, limit int) ([]uuid.UUID, error) {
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
		if key == "time_range" {
			if err := ValidateTimeRange(v); err != nil {
				return nil, err
			}
		}
		if v == nil {
			values[key] = nil
		} else {
			values[key] = *v
		}
	}
	return values, nil
}

func (s *EventService) Update(ctx context.Context, tx *gorm.DB, id uuid.UUID, fields map[string]any) error {
	values, err := normalizeFields(fields)
	if err != nil {
		return err
	}
	return s.repo.Update(ctx, tx, id, values)
}

// UpdateBatch 不启动事务；需要全有或全无时由调用方传入 tx。
func (s *EventService) UpdateBatch(ctx context.Context, tx *gorm.DB, updates map[uuid.UUID]map[string]any) error {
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

func (s *EventService) Delete(ctx context.Context, tx *gorm.DB, id uuid.UUID) error {
	return s.repo.Delete(ctx, tx, id)
}

func (s *EventService) DeleteBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) error {
	return s.repo.DeleteBatch(ctx, tx, ids)
}
