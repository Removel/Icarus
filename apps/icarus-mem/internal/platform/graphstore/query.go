package graphstore

import (
	"context"
	"fmt"
	"strings"

	"github.com/FalkorDB/falkordb-go/v2"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
)

// Direction 表示图遍历的关系方向。
type Direction string

const (
	DirectionOut  Direction = "out"
	DirectionIn   Direction = "in"
	DirectionBoth Direction = "both"
)

// Neighbor 表示一次邻接遍历命中的目标节点与关系信息。
type Neighbor[T any] struct {
	Node      T
	RelType   string
	Direction Direction
	EdgeProps map[string]any
}

// Neighbors 查询指定节点的邻接节点与边属性；relType 或 targetLabel 为空时不限制。
func Neighbors[T any](ctx context.Context, c *Client, start NodeRef, relType string, dir Direction, targetLabel string, limit int) ([]Neighbor[T], error) {
	if err := ensureClient(c); err != nil {
		return nil, err
	}
	startLabel, startProp, startID, err := normalizeNodeRef(start)
	if err != nil {
		return nil, err
	}
	relFilter := ""
	if strings.TrimSpace(relType) != "" {
		if err := ValidateIdentifier(relType); err != nil {
			return nil, err
		}
		relFilter = ":" + relType
	}
	targetFilter := ""
	if strings.TrimSpace(targetLabel) != "" {
		if err := ValidateIdentifier(targetLabel); err != nil {
			return nil, err
		}
		targetFilter = ":" + targetLabel
	}
	limit = clampLimit(limit)

	var pattern, dirExpr string
	switch dir {
	case "", DirectionOut:
		pattern = fmt.Sprintf("(s:%s {%s: $id})-[r%s]->(t%s)", startLabel, startProp, relFilter, targetFilter)
		dirExpr = "'out'"
	case DirectionIn:
		pattern = fmt.Sprintf("(s:%s {%s: $id})<-[r%s]-(t%s)", startLabel, startProp, relFilter, targetFilter)
		dirExpr = "'in'"
	case DirectionBoth:
		pattern = fmt.Sprintf("(s:%s {%s: $id})-[r%s]-(t%s)", startLabel, startProp, relFilter, targetFilter)
		dirExpr = "CASE WHEN startNode(r) = s THEN 'out' ELSE 'in' END"
	default:
		return nil, fmt.Errorf("%w: 不支持的遍历方向 %q", gorm.ErrInvalidData, dir)
	}

	cypher := fmt.Sprintf(
		"MATCH %s RETURN properties(t) AS node_props, type(r) AS rel_type, properties(r) AS edge_props, %s AS dir LIMIT $limit",
		pattern, dirExpr,
	)
	result, err := c.Read(ctx, cypher, map[string]any{
		"id":    startID,
		"limit": limit,
	})
	if err != nil {
		return nil, err
	}

	items := make([]Neighbor[T], 0)
	if result == nil {
		return items, nil
	}
	for result.Next() {
		rec := result.Record()
		node, err := decodeRecordProps[T](rec, "node_props")
		if err != nil {
			return nil, err
		}
		rawRelType, _ := rec.Get("rel_type")
		relStr, _ := rawRelType.(string)
		rawDir, _ := rec.Get("dir")
		dirStr, _ := rawDir.(string)
		rawEdgeProps, _ := rec.Get("edge_props")
		edgeProps, ok := rawEdgeProps.(map[string]any)
		if !ok && rawEdgeProps != nil {
			return nil, fmt.Errorf("%w: 边属性类型异常 %T", apperr.ErrGraphStore, rawEdgeProps)
		}
		if edgeProps == nil {
			edgeProps = map[string]any{}
		}
		items = append(items, Neighbor[T]{
			Node:      node,
			RelType:   relStr,
			Direction: Direction(dirStr),
			EdgeProps: edgeProps,
		})
	}
	return items, nil
}

// ReadRows 使用只读依赖执行查询，与 QueryRows 共用结果扫描。
func ReadRows[T any](ctx context.Context, c Reader, cypher string, params map[string]any, scan func(*falkordb.Record) (T, error)) ([]T, error) {
	if c == nil {
		return nil, apperr.New(apperr.CodeServiceUnavailable, "未配置图存储服务", gorm.ErrInvalidDB)
	}
	if client, ok := c.(*Client); ok {
		if err := ensureClient(client); err != nil {
			return nil, err
		}
	}
	if scan == nil {
		return nil, fmt.Errorf("%w: scan 回调不能为空", gorm.ErrInvalidData)
	}
	result, err := c.Read(ctx, cypher, params)
	if err != nil {
		return nil, err
	}
	return scanRows(result, scan)
}

// QueryRows 执行自定义 Cypher 并通过 scan 映射每条记录。
func QueryRows[T any](ctx context.Context, c *Client, readOnly bool, cypher string, params map[string]any, scan func(*falkordb.Record) (T, error)) ([]T, error) {
	if err := ensureClient(c); err != nil {
		return nil, err
	}
	if scan == nil {
		return nil, fmt.Errorf("%w: scan 回调不能为空", gorm.ErrInvalidData)
	}
	var (
		result *falkordb.QueryResult
		err    error
	)
	if readOnly {
		result, err = c.Read(ctx, cypher, params)
	} else {
		result, err = c.Exec(ctx, cypher, params)
	}
	if err != nil {
		return nil, err
	}
	return scanRows(result, scan)
}

func scanRows[T any](result *falkordb.QueryResult, scan func(*falkordb.Record) (T, error)) ([]T, error) {
	rows := make([]T, 0)
	if result == nil {
		return rows, nil
	}
	for result.Next() {
		rec := result.Record()
		if rec == nil {
			return nil, fmt.Errorf("%w: 查询结果记录为空", apperr.ErrGraphStore)
		}
		item, err := scan(rec)
		if err != nil {
			return nil, err
		}
		rows = append(rows, item)
	}
	return rows, nil
}
