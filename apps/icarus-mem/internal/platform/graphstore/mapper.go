package graphstore

import (
	"fmt"
	"math"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/FalkorDB/falkordb-go/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
)

// GraphNoder 允许节点结构体声明自身的 FalkorDB Label。
type GraphNoder interface {
	GraphLabel() string
}

type fieldMeta struct {
	index     int
	propName  string
	omitEmpty bool
	isID      bool
}

type structMeta struct {
	fields  []fieldMeta
	idField *fieldMeta
	err     error
}

var (
	metaCache sync.Map
	uuidType  = reflect.TypeOf(uuid.UUID{})
	timeType  = reflect.TypeOf(time.Time{})
)

func resolveNodeLabel[T any](explicit string) (string, error) {
	if strings.TrimSpace(explicit) != "" {
		if err := ValidateIdentifier(explicit); err != nil {
			return "", err
		}
		return explicit, nil
	}

	var zero T
	t := reflect.TypeOf(zero)
	if t == nil {
		return "", fmt.Errorf("%w: 缺少节点类型或标签", apperr.ErrInvalidGraphIdentifier)
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() == reflect.Struct {
		val := reflect.New(t)
		if noder, ok := val.Interface().(GraphNoder); ok {
			label := noder.GraphLabel()
			if err := ValidateIdentifier(label); err != nil {
				return "", err
			}
			return label, nil
		}
		if noder, ok := val.Elem().Interface().(GraphNoder); ok {
			label := noder.GraphLabel()
			if err := ValidateIdentifier(label); err != nil {
				return "", err
			}
			return label, nil
		}
	}
	return "", fmt.Errorf("%w: 节点类型未实现 GraphNoder 且未指定标签", apperr.ErrInvalidGraphIdentifier)
}

func resolveIDProp[T any](explicit string) (string, error) {
	if strings.TrimSpace(explicit) != "" {
		if err := ValidateIdentifier(explicit); err != nil {
			return "", err
		}
		return explicit, nil
	}
	var zero T
	t := reflect.TypeOf(zero)
	if t != nil {
		if t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		if t.Kind() == reflect.Struct {
			meta, err := getStructMeta(t)
			if err != nil {
				return "", err
			}
			if meta.idField != nil {
				return meta.idField.propName, nil
			}
		}
	}
	return "id", nil
}

func getStructMeta(t reflect.Type) (*structMeta, error) {
	if cached, ok := metaCache.Load(t); ok {
		m := cached.(*structMeta)
		return m, m.err
	}
	m := buildStructMeta(t)
	metaCache.Store(t, m)
	return m, m.err
}

func buildStructMeta(t reflect.Type) *structMeta {
	if t.Kind() != reflect.Struct {
		return &structMeta{err: fmt.Errorf("%w: 图映射目标必须是结构体，实际为 %s", gorm.ErrInvalidData, t.Kind())}
	}
	meta := &structMeta{}
	explicitIDCount := 0
	var defaultID *fieldMeta

	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.PkgPath != "" {
			continue
		}
		prop, omitEmpty, isID, skip := parseFieldTag(f)
		if skip {
			continue
		}
		if err := ValidateIdentifier(prop); err != nil {
			return &structMeta{err: err}
		}
		fm := fieldMeta{index: i, propName: prop, omitEmpty: omitEmpty, isID: isID}
		meta.fields = append(meta.fields, fm)
		ptr := &meta.fields[len(meta.fields)-1]
		if isID {
			explicitIDCount++
			meta.idField = ptr
		} else if prop == "id" && defaultID == nil {
			defaultID = ptr
		}
	}
	if explicitIDCount > 1 {
		return &structMeta{err: fmt.Errorf("%w: 结构体只能声明一个 ,id 主属性", gorm.ErrInvalidData)}
	}
	if meta.idField == nil {
		meta.idField = defaultID
	}
	return meta
}

func parseFieldTag(f reflect.StructField) (prop string, omitEmpty, isID, skip bool) {
	if gTag, ok := f.Tag.Lookup("graph"); ok {
		if gTag == "-" {
			return "", false, false, true
		}
		parts := strings.Split(gTag, ",")
		prop = parts[0]
		for _, opt := range parts[1:] {
			switch strings.TrimSpace(opt) {
			case "omitempty":
				omitEmpty = true
			case "id":
				isID = true
			}
		}
	}
	if prop == "" {
		if jTag, ok := f.Tag.Lookup("json"); ok {
			if jTag == "-" {
				return "", false, false, true
			}
			parts := strings.Split(jTag, ",")
			prop = parts[0]
			for _, opt := range parts[1:] {
				if strings.TrimSpace(opt) == "omitempty" {
					omitEmpty = true
				}
			}
		}
	}
	if prop == "" {
		prop = f.Name
	}
	return prop, omitEmpty, isID, false
}

func unwrapStructValue[T any](item T) (reflect.Value, error) {
	rv := reflect.ValueOf(item)
	if !rv.IsValid() {
		return reflect.Value{}, fmt.Errorf("%w: 结构体值不能为空", gorm.ErrInvalidData)
	}
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return reflect.Value{}, fmt.Errorf("%w: 结构体指针不能为空", gorm.ErrInvalidData)
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return reflect.Value{}, fmt.Errorf("%w: 必须传入结构体或结构体指针", gorm.ErrInvalidData)
	}
	return rv, nil
}

func encodeNodeProps[T any](item T, requireID bool) (string, any, map[string]any, error) {
	if values, ok := any(item).(map[string]any); ok {
		props, err := NormalizeParams(values)
		if err != nil {
			return "", nil, nil, err
		}
		id := props["id"]
		if requireID && isEmptyIDValue(id) {
			return "", nil, nil, fmt.Errorf("%w: 缺少有效主属性", gorm.ErrInvalidData)
		}
		return "id", id, props, nil
	}

	rv, err := unwrapStructValue(item)
	if err != nil {
		return "", nil, nil, err
	}
	meta, err := getStructMeta(rv.Type())
	if err != nil {
		return "", nil, nil, err
	}

	props := make(map[string]any, len(meta.fields))
	var idProp string
	var idVal any

	for _, fm := range meta.fields {
		fv := rv.Field(fm.index)
		isMetaID := meta.idField != nil && fm.index == meta.idField.index
		if fm.omitEmpty && fv.IsZero() && !(requireID && isMetaID) {
			continue
		}
		norm, err := NormalizeValue(fv.Interface())
		if err != nil {
			if isMetaID {
				return "", nil, nil, fmt.Errorf("%w: 主属性 %s 非法: %v", gorm.ErrInvalidData, fm.propName, err)
			}
			return "", nil, nil, fmt.Errorf("%w: 字段 %s 非法: %v", gorm.ErrInvalidData, fm.propName, err)
		}
		if isMetaID {
			if isEmptyIDValue(norm) {
				if requireID {
					return "", nil, nil, fmt.Errorf("%w: 主属性 %s 不能为空", gorm.ErrInvalidData, fm.propName)
				}
			} else {
				idProp = fm.propName
				idVal = norm
			}
		}
		props[fm.propName] = norm
	}

	if requireID && (meta.idField == nil || isEmptyIDValue(idVal)) {
		return "", nil, nil, fmt.Errorf("%w: 缺少有效主属性", gorm.ErrInvalidData)
	}
	return idProp, idVal, props, nil
}

func encodePropsOnly[T any](item T) (map[string]any, error) {
	_, _, props, err := encodeNodeProps(item, false)
	return props, err
}

func isEmptyIDValue(val any) bool {
	if val == nil {
		return true
	}
	if s, ok := val.(string); ok {
		return strings.TrimSpace(s) == ""
	}
	return false
}

func decodeNode[T any](node *falkordb.Node) (T, error) {
	var zero T
	if node == nil {
		return zero, apperr.ErrGraphNotFound
	}
	return decodePropsMap[T](node.Properties)
}

func decodeEdge[T any](edge *falkordb.Edge) (T, error) {
	var zero T
	if edge == nil {
		return zero, apperr.ErrGraphNotFound
	}
	return decodePropsMap[T](edge.Properties)
}

func decodePropsMap[T any](props map[string]any) (T, error) {
	var zero T
	if _, ok := any(zero).(map[string]any); ok {
		return any(props).(T), nil
	}

	targetType := reflect.TypeOf(zero)
	if targetType == nil {
		return zero, fmt.Errorf("%w: 目标泛型类型无效", gorm.ErrInvalidData)
	}
	isPtr := targetType.Kind() == reflect.Pointer
	structType := targetType
	if isPtr {
		structType = targetType.Elem()
	}
	meta, err := getStructMeta(structType)
	if err != nil {
		return zero, err
	}

	instance := reflect.New(structType)
	elem := instance.Elem()
	for _, fm := range meta.fields {
		raw, exists := props[fm.propName]
		if !exists || raw == nil {
			continue
		}
		if err := assignValue(elem.Field(fm.index), raw); err != nil {
			return zero, fmt.Errorf("%w: 解码字段 %s 失败: %v", apperr.ErrGraphStore, fm.propName, err)
		}
	}

	if isPtr {
		return instance.Interface().(T), nil
	}
	return elem.Interface().(T), nil
}

func assignValue(dst reflect.Value, raw any) error {
	if raw == nil {
		return nil
	}
	if dst.Kind() == reflect.Pointer {
		ptr := reflect.New(dst.Type().Elem())
		if err := assignValue(ptr.Elem(), raw); err != nil {
			return err
		}
		dst.Set(ptr)
		return nil
	}

	if dst.Type() == uuidType {
		str, ok := raw.(string)
		if !ok {
			return fmt.Errorf("UUID 期望 string，实际 %T", raw)
		}
		parsed, err := uuid.Parse(str)
		if err != nil {
			return err
		}
		dst.Set(reflect.ValueOf(parsed))
		return nil
	}
	if dst.Type() == timeType {
		switch v := raw.(type) {
		case string:
			parsed, err := time.Parse(time.RFC3339Nano, v)
			if err != nil {
				parsed, err = time.Parse(time.RFC3339, v)
				if err != nil {
					return err
				}
			}
			dst.Set(reflect.ValueOf(parsed))
			return nil
		case int64:
			dst.Set(reflect.ValueOf(time.UnixMilli(v).UTC()))
			return nil
		default:
			return fmt.Errorf("时间期望 RFC3339 字符串或毫秒整数，实际 %T", raw)
		}
	}

	switch dst.Kind() {
	case reflect.String:
		str, ok := raw.(string)
		if !ok {
			return fmt.Errorf("期望 string，实际 %T", raw)
		}
		dst.SetString(str)
		return nil
	case reflect.Bool:
		b, ok := raw.(bool)
		if !ok {
			return fmt.Errorf("期望 bool，实际 %T", raw)
		}
		dst.SetBool(b)
		return nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := toInt64(raw)
		if err != nil {
			return err
		}
		if dst.OverflowInt(n) {
			return fmt.Errorf("整数 %d 溢出 %s", n, dst.Type())
		}
		dst.SetInt(n)
		return nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := toInt64(raw)
		if err != nil {
			return err
		}
		if n < 0 || dst.OverflowUint(uint64(n)) {
			return fmt.Errorf("无符号整数 %d 溢出 %s", n, dst.Type())
		}
		dst.SetUint(uint64(n))
		return nil
	case reflect.Float32, reflect.Float64:
		f, err := toFloat64(raw)
		if err != nil {
			return err
		}
		if dst.OverflowFloat(f) {
			return fmt.Errorf("浮点数 %g 溢出 %s", f, dst.Type())
		}
		dst.SetFloat(f)
		return nil
	case reflect.Slice:
		rv := reflect.ValueOf(raw)
		if rv.Kind() != reflect.Slice {
			return fmt.Errorf("期望切片，实际 %T", raw)
		}
		slice := reflect.MakeSlice(dst.Type(), rv.Len(), rv.Len())
		for i := 0; i < rv.Len(); i++ {
			if err := assignValue(slice.Index(i), rv.Index(i).Interface()); err != nil {
				return err
			}
		}
		dst.Set(slice)
		return nil
	default:
		return fmt.Errorf("不支持解码目标类型 %s", dst.Type())
	}
}

func toInt64(raw any) (int64, error) {
	switch v := raw.(type) {
	case int64:
		return v, nil
	case int:
		return int64(v), nil
	case int32:
		return int64(v), nil
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v {
			return 0, fmt.Errorf("浮点数 %v 不能无损转为整数", v)
		}
		return int64(v), nil
	default:
		return 0, fmt.Errorf("期望整数，实际 %T", raw)
	}
}

func toFloat64(raw any) (float64, error) {
	switch v := raw.(type) {
	case float64:
		return v, nil
	case float32:
		return float64(v), nil
	case int64:
		return float64(v), nil
	case int:
		return float64(v), nil
	default:
		return 0, fmt.Errorf("期望数值，实际 %T", raw)
	}
}
