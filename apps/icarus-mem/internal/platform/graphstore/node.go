package graphstore

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/FalkorDB/falkordb-go/v2"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
)

const maxBatchSize = 100

// CreateNode 创建单个图节点；节点类型须实现 GraphNoder。
func CreateNode[T any](ctx context.Context, c *Client, item T) (T, error) {
	return CreateNodeWithLabel(ctx, c, "", item)
}

// CreateNodeWithLabel 使用指定或实现的标签创建单个图节点。
func CreateNodeWithLabel[T any](ctx context.Context, c *Client, label string, item T) (T, error) {
	var zero T
	if err := ensureClient(c); err != nil {
		return zero, err
	}
	resolved, err := resolveNodeLabel[T](label)
	if err != nil {
		return zero, err
	}
	_, _, props, err := encodeNodeProps(item, true)
	if err != nil {
		return zero, err
	}
	cypher := fmt.Sprintf("CREATE (n:%s $props) RETURN properties(n) AS props", resolved)
	result, err := c.Exec(ctx, cypher, map[string]any{"props": props})
	if err != nil {
		return zero, err
	}
	return readSingleProps[T](result, "props")
}

// MergeNode 按主属性幂等写入节点。
func MergeNode[T any](ctx context.Context, c *Client, item T) (T, error) {
	return MergeNodeWithLabel(ctx, c, "", item)
}

// MergeNodeWithLabel 使用指定或实现的标签按主属性幂等写入节点。
func MergeNodeWithLabel[T any](ctx context.Context, c *Client, label string, item T) (T, error) {
	var zero T
	if err := ensureClient(c); err != nil {
		return zero, err
	}
	resolved, err := resolveNodeLabel[T](label)
	if err != nil {
		return zero, err
	}
	idProp, idVal, props, err := encodeNodeProps(item, true)
	if err != nil {
		return zero, err
	}
	cypher := fmt.Sprintf("MERGE (n:%s {%s: $id}) SET n += $props RETURN properties(n) AS props", resolved, idProp)
	result, err := c.Exec(ctx, cypher, map[string]any{"id": idVal, "props": props})
	if err != nil {
		return zero, err
	}
	return readSingleProps[T](result, "props")
}

// MergeNodes 按主属性批量幂等写入节点（单批 1..100 条）。
func MergeNodes[T any](ctx context.Context, c *Client, items []T) ([]T, error) {
	return MergeNodesWithLabel(ctx, c, "", items)
}

// MergeNodesWithLabel 使用指定或实现的标签批量幂等写入节点（单批 1..100 条）。
func MergeNodesWithLabel[T any](ctx context.Context, c *Client, label string, items []T) ([]T, error) {
	if err := ensureClient(c); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, gorm.ErrEmptySlice
	}
	if len(items) > maxBatchSize {
		return nil, fmt.Errorf("%w: 单次批量写入最多 %d 条", gorm.ErrInvalidData, maxBatchSize)
	}
	resolved, err := resolveNodeLabel[T](label)
	if err != nil {
		return nil, err
	}

	var idProp string
	rows := make([]map[string]any, 0, len(items))
	seen := make(map[any]bool, len(items))
	for i, item := range items {
		propName, idVal, props, err := encodeNodeProps(item, true)
		if err != nil {
			return nil, fmt.Errorf("%w: 第 %d 项参数错误: %v", gorm.ErrInvalidData, i, err)
		}
		if idProp == "" {
			idProp = propName
		}
		if seen[idVal] {
			return nil, fmt.Errorf("%w: 批量写入包含重复主键 %v", gorm.ErrInvalidData, idVal)
		}
		seen[idVal] = true
		rows = append(rows, map[string]any{"id": idVal, "props": props})
	}

	cypher := fmt.Sprintf("UNWIND $items AS row MERGE (n:%s {%s: row.id}) SET n += row.props RETURN properties(n) AS props", resolved, idProp)
	result, err := c.Exec(ctx, cypher, map[string]any{"items": rows})
	if err != nil {
		return nil, err
	}
	return readManyProps[T](result, "props")
}

// GetNode 按主属性读取单个节点，未命中时返回 apperr.ErrGraphNotFound。
func GetNode[T any](ctx context.Context, c *Client, id any) (T, error) {
	return GetNodeWithLabel[T](ctx, c, "", id)
}

// GetNodeWithLabel 使用指定或实现的标签按主属性读取节点。
func GetNodeWithLabel[T any](ctx context.Context, c *Client, label string, id any) (T, error) {
	var zero T
	if err := ensureClient(c); err != nil {
		return zero, err
	}
	resolved, err := resolveNodeLabel[T](label)
	if err != nil {
		return zero, err
	}
	idProp, err := resolveIDProp[T]("")
	if err != nil {
		return zero, err
	}
	normID, err := NormalizeValue(id)
	if err != nil || isEmptyIDValue(normID) {
		return zero, fmt.Errorf("%w: 主属性 %s 无效", gorm.ErrInvalidData, idProp)
	}
	cypher := fmt.Sprintf("MATCH (n:%s {%s: $id}) RETURN properties(n) AS props LIMIT 1", resolved, idProp)
	result, err := c.Read(ctx, cypher, map[string]any{"id": normID})
	if err != nil {
		return zero, err
	}
	return readSingleProps[T](result, "props")
}

// FindNodes 按属性等值条件检索节点列表；无结果返回空切片。
func FindNodes[T any](ctx context.Context, c *Client, filter map[string]any, limit int) ([]T, error) {
	return FindNodesWithLabel[T](ctx, c, "", filter, limit)
}

// FindNodesWithLabel 使用指定或实现的标签按属性等值条件检索节点列表。
func FindNodesWithLabel[T any](ctx context.Context, c *Client, label string, filter map[string]any, limit int) ([]T, error) {
	if err := ensureClient(c); err != nil {
		return nil, err
	}
	resolved, err := resolveNodeLabel[T](label)
	if err != nil {
		return nil, err
	}
	limit = clampLimit(limit)

	params := map[string]any{"limit": limit}
	clauses := make([]string, 0, len(filter))
	if len(filter) > 0 {
		keys := make([]string, 0, len(filter))
		for k := range filter {
			if err := ValidateIdentifier(k); err != nil {
				return nil, err
			}
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for i, k := range keys {
			val, err := NormalizeValue(filter[k])
			if err != nil {
				return nil, fmt.Errorf("%w: 过滤字段 %s 非法: %v", gorm.ErrInvalidData, k, err)
			}
			if val == nil {
				clauses = append(clauses, fmt.Sprintf("n.%s IS NULL", k))
				continue
			}
			paramName := fmt.Sprintf("f_%d", i)
			clauses = append(clauses, fmt.Sprintf("n.%s = $%s", k, paramName))
			params[paramName] = val
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "MATCH (n:%s)", resolved)
	if len(clauses) > 0 {
		b.WriteString(" WHERE ")
		b.WriteString(strings.Join(clauses, " AND "))
	}
	b.WriteString(" RETURN properties(n) AS props LIMIT $limit")

	result, err := c.Read(ctx, b.String(), params)
	if err != nil {
		return nil, err
	}
	return readManyProps[T](result, "props")
}

// UpdateNode 局部更新默认以 "id" 为主键的节点属性；保留零值，传 nil 表示删除对应属性，未命中返回 ErrGraphNotFound。
func UpdateNode(ctx context.Context, c *Client, label string, id any, fields map[string]any) error {
	return UpdateNodeRef(ctx, c, NodeRef{Label: label, ID: id}, fields)
}

// UpdateNodeRef 使用显式 NodeRef（支持自定义主键属性名）局部更新节点属性。
func UpdateNodeRef(ctx context.Context, c *Client, ref NodeRef, fields map[string]any) error {
	if err := ensureClient(c); err != nil {
		return err
	}
	label, idProp, normID, err := normalizeNodeRef(ref)
	if err != nil {
		return err
	}
	if len(fields) == 0 {
		return fmt.Errorf("%w: 至少提供一个更新字段", gorm.ErrInvalidData)
	}
	normFields, err := NormalizeParams(fields)
	if err != nil {
		return err
	}
	cypher := fmt.Sprintf("MATCH (n:%s {%s: $id}) SET n += $props RETURN count(n) AS updated", label, idProp)
	result, err := c.Exec(ctx, cypher, map[string]any{"id": normID, "props": normFields})
	if err != nil {
		return err
	}
	return expectPositiveCount(result, "updated")
}

// DeleteNode 删除默认以 "id" 为主键的节点，detach 为 true 时同时删除其关联边；未命中返回 ErrGraphNotFound。
func DeleteNode(ctx context.Context, c *Client, label string, id any, detach bool) error {
	return DeleteNodeRef(ctx, c, NodeRef{Label: label, ID: id}, detach)
}

// DeleteNodeRef 使用显式 NodeRef（支持自定义主键属性名）删除节点。
func DeleteNodeRef(ctx context.Context, c *Client, ref NodeRef, detach bool) error {
	if err := ensureClient(c); err != nil {
		return err
	}
	label, idProp, normID, err := normalizeNodeRef(ref)
	if err != nil {
		return err
	}
	action := "DELETE n"
	if detach {
		action = "DETACH DELETE n"
	}
	cypher := fmt.Sprintf("MATCH (n:%s {%s: $id}) %s", label, idProp, action)
	result, err := c.Exec(ctx, cypher, map[string]any{"id": normID})
	if err != nil {
		return err
	}
	if result.NodesDeleted() == 0 {
		return apperr.ErrGraphNotFound
	}
	return nil
}

func clampLimit(limit int) int {
	if limit < 1 {
		return 20
	}
	if limit > maxBatchSize {
		return maxBatchSize
	}
	return limit
}

func readSingleProps[T any](result *falkordb.QueryResult, col string) (T, error) {
	var zero T
	if result == nil || !result.Next() {
		return zero, apperr.ErrGraphNotFound
	}
	return decodeRecordProps[T](result.Record(), col)
}

func readManyProps[T any](result *falkordb.QueryResult, col string) ([]T, error) {
	items := make([]T, 0)
	if result == nil {
		return items, nil
	}
	for result.Next() {
		item, err := decodeRecordProps[T](result.Record(), col)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, nil
}

func decodeRecordProps[T any](rec *falkordb.Record, col string) (T, error) {
	var zero T
	if rec == nil {
		return zero, fmt.Errorf("%w: 查询结果记录为空", apperr.ErrGraphStore)
	}
	val, ok := rec.Get(col)
	if !ok {
		return zero, fmt.Errorf("%w: 查询结果缺少列 %s", apperr.ErrGraphStore, col)
	}
	switch v := val.(type) {
	case map[string]any:
		return decodePropsMap[T](v)
	case *falkordb.Node:
		return decodeNode[T](v)
	case *falkordb.Edge:
		return decodeEdge[T](v)
	default:
		return zero, fmt.Errorf("%w: 不支持的属性列类型 %T", apperr.ErrGraphStore, val)
	}
}

func expectPositiveCount(result *falkordb.QueryResult, col string) error {
	if result == nil || !result.Next() {
		return apperr.ErrGraphNotFound
	}
	rec := result.Record()
	if rec == nil {
		return fmt.Errorf("%w: 查询结果记录为空", apperr.ErrGraphStore)
	}
	val, ok := rec.Get(col)
	if !ok {
		return fmt.Errorf("%w: 查询结果缺少计数列 %s", apperr.ErrGraphStore, col)
	}
	n, err := toInt64(val)
	if err != nil {
		return fmt.Errorf("%w: %v", apperr.ErrGraphStore, err)
	}
	if n <= 0 {
		return apperr.ErrGraphNotFound
	}
	return nil
}

func expectExactCount(result *falkordb.QueryResult, col string, expected int64) error {
	if result == nil || !result.Next() {
		return apperr.ErrGraphNotFound
	}
	rec := result.Record()
	if rec == nil {
		return fmt.Errorf("%w: 查询结果记录为空", apperr.ErrGraphStore)
	}
	val, ok := rec.Get(col)
	if !ok {
		return fmt.Errorf("%w: 查询结果缺少计数列 %s", apperr.ErrGraphStore, col)
	}
	n, err := toInt64(val)
	if err != nil {
		return fmt.Errorf("%w: %v", apperr.ErrGraphStore, err)
	}
	if n != expected {
		return apperr.ErrGraphNotFound
	}
	return nil
}
