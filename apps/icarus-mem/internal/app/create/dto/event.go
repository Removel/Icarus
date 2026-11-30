package dto

import (
	"encoding/json"
	"strings"

	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

// EventCreateRequest 不接受身份、状态、层级或使用统计，类型策略由编排层确定。
// DecayDays 必须显式提供正数或 null；评分指针用于保留合法的 0。
type EventCreateRequest struct {
	Content     string          `json:"content"`
	TimeText    *string         `json:"time_text"`
	TimeRange   *string         `json:"time_range"`
	Importance  *float32        `json:"importance"`
	SourceTrust *float32        `json:"source_trust"`
	Source      string          `json:"source"`
	SourceRef   *string         `json:"source_ref"`
	DecayDays   json.RawMessage `json:"decay_days"`
	Embedding   json.RawMessage `json:"embedding"`
}

type EventCreateBatchRequest struct {
	Items []EventCreateRequest `json:"items"`
}

type EventCreateResponse struct {
	Memory memory.MemoryResponse `json:"memory"`
	Event  event.EventResponse   `json:"event"`
}

type EventCreateBatchResponse struct {
	Items []EventCreateResponse `json:"items"`
}

// Models 在业务写入前收集字段错误，不生成身份、不连接存储、不推断自然语言时间。
func (r EventCreateRequest) Models() (*memory.Memory, *event.Event, error) {
	issues := make([]EventCreateIssue, 0)
	add := func(path, reason, suggestion string) {
		issues = append(issues, EventCreateIssue{ObjectType: "event", Path: path, Reason: reason, Suggestion: suggestion})
	}
	if strings.TrimSpace(r.Content) == "" {
		add("content", "必须提供非空白的完整事件描述", "填写完整事件描述")
	}
	metadataRequest := memory.MemoryCreateRequest{
		Kind: "event", Tier: "short", Importance: r.Importance, SourceTrust: r.SourceTrust,
		Source: r.Source, SourceRef: r.SourceRef, DecayDays: r.DecayDays, Embedding: r.Embedding,
	}
	issues = append(issues, validateCreateMetadata(metadataRequest)...)
	if err := event.ValidateTimeRange(r.TimeRange); err != nil {
		add("time_range", err.Error(), "提供有效的绝对时间范围；无法可靠估计时使用 null")
	}
	// PostgreSQL 文本列不支持 NUL，提前定位，避免写主表之后才在副表失败。
	for _, field := range []struct {
		path  string
		value *string
	}{
		{"content", &r.Content}, {"time_text", r.TimeText},
	} {
		if field.value != nil && strings.ContainsRune(*field.value, 0) {
			add(field.path, "文本不能包含 NUL 字符", "移除不可存储的 NUL 字符")
		}
	}
	if len(issues) > 0 {
		return nil, nil, &EventCreateError{Stage: "validate", Outcome: "not_applied", Issues: issues, Cause: gorm.ErrInvalidData}
	}
	metadata, err := metadataRequest.Model()
	if err != nil {
		return nil, nil, &EventCreateError{
			Stage: "validate", Outcome: "not_applied", Cause: gorm.ErrInvalidData,
			Issues: []EventCreateIssue{{ObjectType: "event", Path: "", Reason: "元数据转换失败，请检查评分、衰减与向量格式"}},
		}
	}
	metadata.Status = "active"
	return metadata, &event.Event{Content: r.Content, TimeText: r.TimeText, TimeRange: r.TimeRange}, nil
}
