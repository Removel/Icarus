package entity

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// EntityService 校验单表形状，不验证主表类型或关系；不依赖 HTTP 上下文。
type EntityService struct{ repo *EntityRepository }

func NewEntityService(repo *EntityRepository) *EntityService { return &EntityService{repo: repo} }

func validateModel(item *Entity) error {
	if item == nil || item.MemoryID == uuid.Nil {
		return gorm.ErrInvalidData
	}
	nonblank := func(value *string) bool { return value != nil && strings.TrimSpace(*value) != "" }
	switch item.NodeType {
	case "entity":
		if !nonblank(item.EntityType) || !nonblank(item.Name) || item.AttrKey != nil || len(item.AttrValue) != 0 {
			return gorm.ErrInvalidData
		}
	case "attribute":
		if item.EntityType != nil || item.Name != nil || !nonblank(item.AttrKey) || !json.Valid(item.AttrValue) {
			return gorm.ErrInvalidData
		}
	default:
		return gorm.ErrInvalidData
	}
	return nil
}

func (s *EntityService) Create(ctx context.Context, tx *gorm.DB, item *Entity) error {
	if err := validateModel(item); err != nil {
		return err
	}
	return s.repo.Create(ctx, tx, item)
}

func (s *EntityService) CreateBatch(ctx context.Context, tx *gorm.DB, items []Entity) error {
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

func (s *EntityService) Get(ctx context.Context, tx *gorm.DB, id uuid.UUID) (*Entity, error) {
	return s.repo.Get(ctx, tx, id)
}

func (s *EntityService) GetBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Entity, error) {
	return s.repo.GetBatch(ctx, tx, ids)
}

func (s *EntityService) List(ctx context.Context, tx *gorm.DB, page, limit int) ([]Entity, int64, error) {
	return s.repo.List(ctx, tx, page, limit)
}

func (s *EntityService) ViewMemoryIDs(ctx context.Context, tx *gorm.DB, view string) (*gorm.DB, error) {
	return s.repo.ViewMemoryIDs(ctx, tx, view)
}

func (s *EntityService) SearchMemoryIDs(ctx context.Context, tx *gorm.DB, tokens []string, limit int) ([]uuid.UUID, error) {
	return s.repo.SearchMemoryIDs(ctx, tx, tokens, limit)
}

func (s *EntityService) SearchMemoryIDsPage(ctx context.Context, tx *gorm.DB, tokens []string, allowedIDs []uuid.UUID, beforeID uuid.UUID, limit int) ([]uuid.UUID, error) {
	return s.repo.SearchMemoryIDsPage(ctx, tx, tokens, allowedIDs, beforeID, limit)
}

// nullableString 接受模型字段与平坦 map 的可空字符串，不接受表达式等隐式转换。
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

// normalizeFields 保留 SQL NULL 与 JSON null；原生数值、false、容器按 JSON 编码。
func normalizeFields(fields map[string]any) (map[string]any, error) {
	if !validFields(fields) {
		return nil, gorm.ErrInvalidData
	}
	values := make(map[string]any, len(fields))
	for key, value := range fields {
		switch key {
		case "node_type":
			v, ok := value.(string)
			if !ok || (v != "entity" && v != "attribute") {
				return nil, gorm.ErrInvalidData
			}
			values[key] = v
		case "entity_type", "name", "attr_key":
			v, ok := nullableString(value)
			if !ok {
				return nil, gorm.ErrInvalidData
			}
			if v == nil {
				values[key] = nil
			} else {
				values[key] = *v
			}
		case "attr_value":
			if value == nil {
				values[key] = nil
				continue
			}
			var raw []byte
			switch v := value.(type) {
			case datatypes.JSON:
				raw = v
			case json.RawMessage:
				raw = v
			case []byte:
				raw = v
			default:
				var err error
				raw, err = json.Marshal(value)
				if err != nil {
					return nil, gorm.ErrInvalidData
				}
			}
			if len(raw) == 0 {
				values[key] = nil
				continue
			}
			if !json.Valid(raw) {
				return nil, gorm.ErrInvalidData
			}
			values[key] = datatypes.JSON(append([]byte(nil), raw...))
		}
	}
	return values, nil
}

func applyFields(item *Entity, fields map[string]any) {
	for key, value := range fields {
		switch key {
		case "node_type":
			item.NodeType = value.(string)
		case "entity_type":
			item.EntityType, _ = nullableString(value)
		case "name":
			item.Name, _ = nullableString(value)
		case "attr_key":
			item.AttrKey, _ = nullableString(value)
		case "attr_value":
			if value == nil {
				item.AttrValue = nil
			} else {
				item.AttrValue = value.(datatypes.JSON)
			}
		}
	}
}

// Update 合并当前行后校验互斥形状，未传字段保持原值；最终并发一致性仍由数据库 CHECK 保证。
func (s *EntityService) Update(ctx context.Context, tx *gorm.DB, id uuid.UUID, fields map[string]any) error {
	values, err := normalizeFields(fields)
	if err != nil {
		return err
	}
	item, err := s.repo.Get(ctx, tx, id)
	if err != nil {
		return err
	}
	applyFields(item, values)
	if err := validateModel(item); err != nil {
		return err
	}
	return s.repo.Update(ctx, tx, id, values)
}

// UpdateBatch 预先校验整个输入，复用调用方事务；没有 tx 时不承诺批量原子性。
func (s *EntityService) UpdateBatch(ctx context.Context, tx *gorm.DB, updates map[uuid.UUID]map[string]any) error {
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
		item, err := s.repo.Get(ctx, tx, id)
		if err != nil {
			return err
		}
		applyFields(item, normalized)
		if err := validateModel(item); err != nil {
			return err
		}
		values[id] = normalized
	}
	return s.repo.UpdateBatch(ctx, tx, values)
}

func (s *EntityService) Delete(ctx context.Context, tx *gorm.DB, id uuid.UUID) error {
	return s.repo.Delete(ctx, tx, id)
}

func (s *EntityService) DeleteBatch(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) error {
	return s.repo.DeleteBatch(ctx, tx, ids)
}
