package graphstore

import (
	"context"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
)

// NodeRef 定位图中的端点节点。IDProp 留空时默认使用 "id"。
type NodeRef struct {
	Label  string
	IDProp string
	ID     any
}

// EdgeInput 表示批量建边时的单条输入。
type EdgeInput[T any] struct {
	From  NodeRef
	To    NodeRef
	Props T
}

func normalizeNodeRef(ref NodeRef) (label, idProp string, idVal any, err error) {
	if err := ValidateIdentifier(ref.Label); err != nil {
		return "", "", nil, err
	}
	idProp = strings.TrimSpace(ref.IDProp)
	if idProp == "" {
		idProp = "id"
	} else if err := ValidateIdentifier(idProp); err != nil {
		return "", "", nil, err
	}
	normID, err := NormalizeValue(ref.ID)
	if err != nil || isEmptyIDValue(normID) {
		return "", "", nil, fmt.Errorf("%w: 节点引用 %s.%s 无效", gorm.ErrInvalidData, ref.Label, idProp)
	}
	return ref.Label, idProp, normID, nil
}

// CreateEdge 在两个已存在节点之间创建关系；任一端点不存在时返回 ErrGraphNotFound。
func CreateEdge[T any](ctx context.Context, c *Client, from, to NodeRef, relType string, item T) (T, error) {
	var zero T
	if err := ensureClient(c); err != nil {
		return zero, err
	}
	if err := ValidateIdentifier(relType); err != nil {
		return zero, err
	}
	fromLabel, fromProp, fromID, err := normalizeNodeRef(from)
	if err != nil {
		return zero, err
	}
	toLabel, toProp, toID, err := normalizeNodeRef(to)
	if err != nil {
		return zero, err
	}
	props, err := encodePropsOnly(item)
	if err != nil {
		return zero, err
	}

	cypher := fmt.Sprintf(
		"MATCH (a:%s {%s: $from_id}), (b:%s {%s: $to_id}) CREATE (a)-[r:%s $props]->(b) RETURN properties(r) AS props",
		fromLabel, fromProp, toLabel, toProp, relType,
	)
	result, err := c.Exec(ctx, cypher, map[string]any{
		"from_id": fromID,
		"to_id":   toID,
		"props":   props,
	})
	if err != nil {
		return zero, err
	}
	return readSingleProps[T](result, "props")
}

// MergeEdge 按 matchKey（为空则按端点与关系类型）幂等建立或更新关系；端点不存在返回 ErrGraphNotFound。
func MergeEdge[T any](ctx context.Context, c *Client, from, to NodeRef, relType string, matchKey string, item T) (T, error) {
	var zero T
	if err := ensureClient(c); err != nil {
		return zero, err
	}
	if err := ValidateIdentifier(relType); err != nil {
		return zero, err
	}
	fromLabel, fromProp, fromID, err := normalizeNodeRef(from)
	if err != nil {
		return zero, err
	}
	toLabel, toProp, toID, err := normalizeNodeRef(to)
	if err != nil {
		return zero, err
	}
	props, err := encodePropsOnly(item)
	if err != nil {
		return zero, err
	}

	params := map[string]any{
		"from_id": fromID,
		"to_id":   toID,
		"props":   props,
	}
	var cypher string
	if strings.TrimSpace(matchKey) != "" {
		if err := ValidateIdentifier(matchKey); err != nil {
			return zero, err
		}
		matchVal, ok := props[matchKey]
		if !ok || isEmptyIDValue(matchVal) {
			return zero, fmt.Errorf("%w: 关系匹配键 %s 缺失或为空", gorm.ErrInvalidData, matchKey)
		}
		params["match_val"] = matchVal
		cypher = fmt.Sprintf(
			"MATCH (a:%s {%s: $from_id}), (b:%s {%s: $to_id}) MERGE (a)-[r:%s {%s: $match_val}]->(b) SET r += $props RETURN properties(r) AS props",
			fromLabel, fromProp, toLabel, toProp, relType, matchKey,
		)
	} else {
		cypher = fmt.Sprintf(
			"MATCH (a:%s {%s: $from_id}), (b:%s {%s: $to_id}) MERGE (a)-[r:%s]->(b) SET r += $props RETURN properties(r) AS props",
			fromLabel, fromProp, toLabel, toProp, relType,
		)
	}

	result, err := c.Exec(ctx, cypher, params)
	if err != nil {
		return zero, err
	}
	return readSingleProps[T](result, "props")
}

// MergeEdges 批量幂等建立同构端点标签的关系（单批 1..100 条）；任一端点缺失时整体不写并返回 ErrGraphNotFound。
func MergeEdges[T any](ctx context.Context, c *Client, relType string, matchKey string, items []EdgeInput[T]) error {
	if err := ensureClient(c); err != nil {
		return err
	}
	if err := ValidateIdentifier(relType); err != nil {
		return err
	}
	if len(items) == 0 {
		return gorm.ErrEmptySlice
	}
	if len(items) > maxBatchSize {
		return fmt.Errorf("%w: 单次批量建边最多 %d 条", gorm.ErrInvalidData, maxBatchSize)
	}
	useMatchKey := strings.TrimSpace(matchKey) != ""
	if useMatchKey {
		if err := ValidateIdentifier(matchKey); err != nil {
			return err
		}
	}

	var fromLabel, fromProp, toLabel, toProp string
	rows := make([]map[string]any, 0, len(items))
	for i, item := range items {
		fl, fp, fid, err := normalizeNodeRef(item.From)
		if err != nil {
			return fmt.Errorf("%w: 第 %d 条边起点错误: %v", gorm.ErrInvalidData, i, err)
		}
		tl, tp, tid, err := normalizeNodeRef(item.To)
		if err != nil {
			return fmt.Errorf("%w: 第 %d 条边终点错误: %v", gorm.ErrInvalidData, i, err)
		}
		if i == 0 {
			fromLabel, fromProp, toLabel, toProp = fl, fp, tl, tp
		} else if fl != fromLabel || fp != fromProp || tl != toLabel || tp != toProp {
			return fmt.Errorf("%w: 批量建边要求同批端点标签与主属性名一致", gorm.ErrInvalidData)
		}
		props, err := encodePropsOnly(item.Props)
		if err != nil {
			return fmt.Errorf("%w: 第 %d 条边属性错误: %v", gorm.ErrInvalidData, i, err)
		}
		row := map[string]any{
			"from_id": fid,
			"to_id":   tid,
			"props":   props,
		}
		if useMatchKey {
			mv, ok := props[matchKey]
			if !ok || isEmptyIDValue(mv) {
				return fmt.Errorf("%w: 第 %d 条边缺少匹配键 %s", gorm.ErrInvalidData, i, matchKey)
			}
			row["match_val"] = mv
		}
		rows = append(rows, row)
	}

	var mergeClause string
	if useMatchKey {
		mergeClause = fmt.Sprintf("MERGE (a)-[r:%s {%s: pair.row.match_val}]->(b) SET r += pair.row.props", relType, matchKey)
	} else {
		mergeClause = fmt.Sprintf("MERGE (a)-[r:%s]->(b) SET r += pair.row.props", relType)
	}
	cypher := fmt.Sprintf(
		"UNWIND range(0, size($items)-1) AS idx WITH idx, $items[idx] AS row MATCH (a:%s {%s: row.from_id}), (b:%s {%s: row.to_id}) WITH idx, collect({a: a, b: b, row: row}) AS matched WITH collect({idx: idx, matched: matched}) AS perRow WHERE size(perRow) = $expected AND all(x IN perRow WHERE size(x.matched) = 1) UNWIND perRow AS item UNWIND item.matched AS pair WITH pair.a AS a, pair.b AS b, pair.row AS row %s RETURN count(r) AS merged",
		fromLabel, fromProp, toLabel, toProp, mergeClause,
	)

	result, err := c.Exec(ctx, cypher, map[string]any{
		"items":    rows,
		"expected": len(items),
	})
	if err != nil {
		return err
	}
	return expectExactCount(result, "merged", int64(len(items)))
}

// GetEdge 按关系主属性读取单条边，未命中返回 ErrGraphNotFound。
func GetEdge[T any](ctx context.Context, c *Client, relType string, idProp string, edgeID any) (T, error) {
	var zero T
	if err := ensureClient(c); err != nil {
		return zero, err
	}
	if err := ValidateIdentifier(relType); err != nil {
		return zero, err
	}
	prop, normID, err := normalizeEdgeKey(idProp, edgeID)
	if err != nil {
		return zero, err
	}
	cypher := fmt.Sprintf("MATCH ()-[r:%s {%s: $id}]->() RETURN properties(r) AS props LIMIT 1", relType, prop)
	result, err := c.Read(ctx, cypher, map[string]any{"id": normID})
	if err != nil {
		return zero, err
	}
	return readSingleProps[T](result, "props")
}

// UpdateEdge 局部更新关系属性；保留零值，传 nil 删除属性，未命中返回 ErrGraphNotFound。
func UpdateEdge(ctx context.Context, c *Client, relType string, idProp string, edgeID any, fields map[string]any) error {
	if err := ensureClient(c); err != nil {
		return err
	}
	if err := ValidateIdentifier(relType); err != nil {
		return err
	}
	prop, normID, err := normalizeEdgeKey(idProp, edgeID)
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
	cypher := fmt.Sprintf("MATCH ()-[r:%s {%s: $id}]->() SET r += $props RETURN count(r) AS updated", relType, prop)
	result, err := c.Exec(ctx, cypher, map[string]any{"id": normID, "props": normFields})
	if err != nil {
		return err
	}
	return expectPositiveCount(result, "updated")
}

// DeleteEdge 支持按边主属性删除或按两端节点及关系类型删除，未命中返回 ErrGraphNotFound。
func DeleteEdge(ctx context.Context, c *Client, from, to NodeRef, relType string, idProp string, edgeID any) error {
	if err := ensureClient(c); err != nil {
		return err
	}
	if err := ValidateIdentifier(relType); err != nil {
		return err
	}

	hasFrom := strings.TrimSpace(from.Label) != "" || from.ID != nil
	hasTo := strings.TrimSpace(to.Label) != "" || to.ID != nil
	if hasFrom != hasTo {
		return fmt.Errorf("%w: 按端点删除边时必须同时提供起点和终点", gorm.ErrInvalidData)
	}

	params := make(map[string]any)
	fromPattern, toPattern := "()", "()"
	if hasFrom {
		fl, fp, fid, err := normalizeNodeRef(from)
		if err != nil {
			return err
		}
		tl, tp, tid, err := normalizeNodeRef(to)
		if err != nil {
			return err
		}
		fromPattern = fmt.Sprintf("(a:%s {%s: $from_id})", fl, fp)
		toPattern = fmt.Sprintf("(b:%s {%s: $to_id})", tl, tp)
		params["from_id"] = fid
		params["to_id"] = tid
	}

	relPattern := fmt.Sprintf("[r:%s]", relType)
	if edgeID != nil {
		prop, normID, err := normalizeEdgeKey(idProp, edgeID)
		if err != nil {
			return err
		}
		relPattern = fmt.Sprintf("[r:%s {%s: $edge_id}]", relType, prop)
		params["edge_id"] = normID
	} else if !hasFrom {
		return fmt.Errorf("%w: 删除边必须提供 edgeID 或两端节点引用", gorm.ErrInvalidData)
	}

	cypher := fmt.Sprintf("MATCH %s-%s->%s DELETE r", fromPattern, relPattern, toPattern)
	result, err := c.Exec(ctx, cypher, params)
	if err != nil {
		return err
	}
	if result.RelationshipsDeleted() == 0 {
		return apperr.ErrGraphNotFound
	}
	return nil
}

func normalizeEdgeKey(idProp string, edgeID any) (string, any, error) {
	prop := strings.TrimSpace(idProp)
	if prop == "" {
		prop = "id"
	} else if err := ValidateIdentifier(prop); err != nil {
		return "", nil, err
	}
	normID, err := NormalizeValue(edgeID)
	if err != nil || isEmptyIDValue(normID) {
		return "", nil, fmt.Errorf("%w: 关系主键 %s 无效", gorm.ErrInvalidData, prop)
	}
	return prop, normID, nil
}
