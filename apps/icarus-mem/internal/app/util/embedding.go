// 业务共用的 embedding 文本规则与转换辅助逻辑。
package util

import (
	"context"
	"strings"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/entity"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/rule"
	"github.com/pgvector/pgvector-go"
)

// Embedder 由业务调用方声明，平台 HTTP 客户端隐式实现。
type Embedder interface {
	Embed(context.Context, []string) ([][]float32, error)
}

func GenerateEmbeddings(ctx context.Context, embedder Embedder, texts []string) ([]pgvector.Vector, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	if embedder == nil {
		return nil, apperr.New(apperr.CodeServiceUnavailable, "未配置向量生成服务", nil)
	}
	values, err := embedder.Embed(ctx, texts)
	if err != nil {
		return nil, err
	}
	if len(values) != len(texts) {
		return nil, apperr.New(apperr.CodeServiceUnavailable, "向量生成服务返回数量不符", nil)
	}
	result := make([]pgvector.Vector, len(values))
	for i, value := range values {
		result[i] = pgvector.NewVector(value)
	}
	return result, nil
}

func EventText(item event.Event) string {
	parts := []string{item.Content}
	if item.TimeText != nil {
		parts = append(parts, *item.TimeText)
	}
	return strings.Join(parts, " ")
}
func RuleText(item rule.Rule) string {
	parts := []string{item.Content}
	if item.Condition != nil {
		parts = append(parts, *item.Condition)
	}
	return strings.Join(parts, " ")
}
func EntityText(item entity.Entity) string {
	var parts []string
	for _, v := range []*string{item.EntityType, item.Name, item.AttrKey} {
		if v != nil {
			parts = append(parts, *v)
		}
	}
	if len(item.AttrValue) > 0 {
		parts = append(parts, string(item.AttrValue))
	}
	return strings.Join(parts, " ")
}
func KnowledgeText(item knowledge.Knowledge) string {
	return strings.Join(append([]string{item.Title, item.Description}, item.Tags...), " ")
}
