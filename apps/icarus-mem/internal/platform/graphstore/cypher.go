package graphstore

import (
	"fmt"
	"math"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
)

var identPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ValidateIdentifier 校验 Cypher 标签、关系类型或属性键名，防止命令拼接注入。
func ValidateIdentifier(ident string) error {
	if !identPattern.MatchString(ident) {
		return fmt.Errorf("%w: 非法图标识符 %q", apperr.ErrInvalidGraphIdentifier, ident)
	}
	return nil
}

// NormalizeParams 校验参数键并递归转换为 falkordb-go/v2 支持的标量与容器类型。
func NormalizeParams(params map[string]any) (map[string]any, error) {
	if len(params) == 0 {
		return nil, nil
	}
	normalized := make(map[string]any, len(params))
	for key, val := range params {
		if err := ValidateIdentifier(key); err != nil {
			return nil, err
		}
		v, err := NormalizeValue(val)
		if err != nil {
			return nil, fmt.Errorf("%w: 参数 %s 非法: %v", gorm.ErrInvalidData, key, err)
		}
		normalized[key] = v
	}
	return normalized, nil
}

// NormalizeValue 将常用 Go 值标准化为 falkordb.ToString 可安全处理的白名单类型，避免驱动 panic。
func NormalizeValue(value any) (any, error) {
	if value == nil {
		return nil, nil
	}
	switch v := value.(type) {
	case string:
		if strings.ContainsRune(v, 0) {
			return nil, fmt.Errorf("%w: 字符串不能包含 NUL 字符", gorm.ErrInvalidData)
		}
		return v, nil
	case bool:
		return v, nil
	case int:
		return int64(v), nil
	case int8:
		return int64(v), nil
	case int16:
		return int64(v), nil
	case int32:
		return int64(v), nil
	case int64:
		return v, nil
	case uint:
		if uint64(v) > math.MaxInt64 {
			return nil, fmt.Errorf("%w: 无符号整数超出 int64 范围", gorm.ErrInvalidData)
		}
		return int64(v), nil
	case uint8:
		return int64(v), nil
	case uint16:
		return int64(v), nil
	case uint32:
		return int64(v), nil
	case uint64:
		if v > math.MaxInt64 {
			return nil, fmt.Errorf("%w: 无符号整数超出 int64 范围", gorm.ErrInvalidData)
		}
		return int64(v), nil
	case float32:
		f := float64(v)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("%w: 浮点数必须是有限数值", gorm.ErrInvalidData)
		}
		return f, nil
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("%w: 浮点数必须是有限数值", gorm.ErrInvalidData)
		}
		return v, nil
	case uuid.UUID:
		if v == uuid.Nil {
			return nil, fmt.Errorf("%w: 不允许使用空 UUID", gorm.ErrInvalidData)
		}
		return v.String(), nil
	case time.Time:
		return v.UTC().Format(time.RFC3339Nano), nil
	case []string:
		out := make([]string, len(v))
		for i, item := range v {
			if strings.ContainsRune(item, 0) {
				return nil, fmt.Errorf("%w: 字符串切片元素不能包含 NUL 字符", gorm.ErrInvalidData)
			}
			out[i] = item
		}
		return out, nil
	}

	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Pointer:
		if rv.IsNil() {
			return nil, nil
		}
		return NormalizeValue(rv.Elem().Interface())
	case reflect.String:
		return NormalizeValue(rv.String())
	case reflect.Bool:
		return rv.Bool(), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int(), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		u := rv.Uint()
		if u > math.MaxInt64 {
			return nil, fmt.Errorf("%w: 无符号整数超出 int64 范围", gorm.ErrInvalidData)
		}
		return int64(u), nil
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("%w: 浮点数必须是有限数值", gorm.ErrInvalidData)
		}
		return f, nil
	case reflect.Slice, reflect.Array:
		out := make([]any, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			elem, err := NormalizeValue(rv.Index(i).Interface())
			if err != nil {
				return nil, err
			}
			out[i] = elem
		}
		return out, nil
	case reflect.Map:
		if rv.Type().Key().Kind() != reflect.String {
			return nil, fmt.Errorf("%w: 图参数 map 键必须为 string", gorm.ErrInvalidData)
		}
		out := make(map[string]any, rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			key := iter.Key().String()
			if err := ValidateIdentifier(key); err != nil {
				return nil, err
			}
			val, err := NormalizeValue(iter.Value().Interface())
			if err != nil {
				return nil, err
			}
			out[key] = val
		}
		return out, nil
	default:
		return nil, fmt.Errorf("%w: 不支持的图参数类型 %T", gorm.ErrInvalidData, value)
	}
}
