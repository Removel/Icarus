// Package dto 定义完整记忆创建的传输对象，不增加持久化模型。
package dto

import (
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

// CreateIssue 使用调用方的字段路径和零基索引定位创建问题，不暴露 SQL 或内部连接信息。
type CreateIssue struct {
	ObjectType string `json:"object_type"`
	Index      *int   `json:"index,omitempty"`
	Path       string `json:"path"`
	Reason     string `json:"reason"`
	Suggestion string `json:"suggestion,omitempty"`
}

// CreateError 只将安全详情序列化；Cause 保留错误链供日志与业务码映射使用。
// 提交或回滚结果不确定时，IDs 用于调用方核对，不代表这些对象已创建成功。
type CreateError struct {
	Stage   string        `json:"stage"`
	Outcome string        `json:"outcome"`
	Issues  []CreateIssue `json:"issues"`
	IDs     []uuid.UUID   `json:"ids,omitempty"`
	Cause   error         `json:"-"`
}

func (e *CreateError) Error() string {
	return fmt.Sprintf("create %s: %v", e.Stage, e.Cause)
}
func (e *CreateError) Unwrap() error { return e.Cause }

// 保留事件已使用的公开名称，其他对象直接复用统一创建错误。
type EventCreateIssue = CreateIssue
type EventCreateError = CreateError

// validateCreateMetadata 复用已有 memory 请求类型，集中校验各创建对象共用的元数据。
func validateCreateMetadata(r memory.MemoryCreateRequest) []CreateIssue {
	issues := make([]CreateIssue, 0)
	add := func(path, reason, suggestion string) {
		issues = append(issues, CreateIssue{ObjectType: r.Kind, Path: path, Reason: reason, Suggestion: suggestion})
	}
	if r.Importance == nil || !(*r.Importance >= 0 && *r.Importance <= 1) {
		add("importance", "必须显式提供 0 到 1 的有限数值", "根据记忆价值明确给出评分；0 是合法值")
	}
	if r.SourceTrust == nil || !(*r.SourceTrust >= 0 && *r.SourceTrust <= 1) {
		add("source_trust", "必须显式提供 0 到 1 的有限数值", "根据用户直述、外部观测或模型推断明确给出可信度")
	}
	if strings.TrimSpace(r.Source) == "" {
		add("source", "必须提供非空白的来源类别", "填写实际来源，不要求固定枚举")
	}
	if len(r.DecayDays) == 0 {
		add("decay_days", "缺少衰减配置，漏传不等于不衰减", "显式提供有限正数，或 null 表示不衰减")
	} else if err := memory.ValidateDecayDays(r.DecayDays); err != nil {
		add("decay_days", err.Error(), "显式提供有限正数，或 null 表示不衰减")
	}
	if err := memory.ValidateEmbedding(r.Embedding); err != nil {
		add("embedding", err.Error(), "提供有限数值组成的非空数组，或省略／传 null")
	}
	for _, field := range []struct {
		path  string
		value *string
	}{
		{"source", &r.Source}, {"source_ref", r.SourceRef},
	} {
		if field.value != nil && strings.ContainsRune(*field.value, 0) {
			add(field.path, "文本不能包含 NUL 字符", "移除不可存储的 NUL 字符")
		}
	}
	return issues
}
