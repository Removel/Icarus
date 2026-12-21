package dto

import (
	"encoding/json"
	"strings"

	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/rule"
)

// RuleCreateRequest 的条件是自然语言，不作为表达式执行；身份、状态和初始层级由后端确定。
// DecayDays 沿用明确传参约定，不衰减也必须显式提供 null。
type RuleCreateRequest struct {
	Content     string          `json:"content"`
	Condition   *string         `json:"condition"`
	Importance  *float32        `json:"importance"`
	SourceTrust *float32        `json:"source_trust"`
	Source      string          `json:"source"`
	SourceRef   *string         `json:"source_ref"`
	DecayDays   json.RawMessage `json:"decay_days"`
	Embedding   json.RawMessage `json:"embedding"`
}

type RuleCreateBatchRequest struct {
	Items []RuleCreateRequest `json:"items"`
}

type RuleCreateResponse struct {
	Memory memory.MemoryResponse `json:"memory"`
	Rule   rule.RuleResponse     `json:"rule"`
}

type RuleCreateBatchResponse struct {
	Items []RuleCreateResponse `json:"items"`
}

func (r RuleCreateRequest) Models() (*memory.Memory, *rule.Rule, error) {
	issues := make([]CreateIssue, 0)
	if strings.TrimSpace(r.Content) == "" {
		issues = append(issues, CreateIssue{ObjectType: "rule", Path: "content", Reason: "必须提供非空白的完整行为要求", Suggestion: "填写完整规则，适用条件单独放在 condition"})
	}
	metadataRequest := memory.MemoryCreateRequest{
		Kind: "rule", Tier: "long", Importance: r.Importance, SourceTrust: r.SourceTrust,
		Source: r.Source, SourceRef: r.SourceRef, DecayDays: r.DecayDays, Embedding: r.Embedding,
	}
	issues = append(issues, validateCreateMetadata(metadataRequest)...)
	for _, field := range []struct {
		path  string
		value *string
	}{
		{"content", &r.Content}, {"condition", r.Condition},
	} {
		if field.value != nil && strings.ContainsRune(*field.value, 0) {
			issues = append(issues, CreateIssue{ObjectType: "rule", Path: field.path, Reason: "文本不能包含 NUL 字符", Suggestion: "移除不可存储的 NUL 字符"})
		}
	}
	if len(issues) > 0 {
		return nil, nil, &CreateError{Stage: "validate", Outcome: "not_applied", Issues: issues, Cause: gorm.ErrInvalidData}
	}
	metadata, err := metadataRequest.Model()
	if err != nil {
		return nil, nil, &CreateError{
			Stage: "validate", Outcome: "not_applied", Cause: gorm.ErrInvalidData,
			Issues: []CreateIssue{{ObjectType: "rule", Path: "", Reason: "元数据转换失败，请检查评分、衰减与向量格式"}},
		}
	}
	metadata.Status = "active"
	condition := r.Condition
	if condition != nil && strings.TrimSpace(*condition) == "" {
		condition = nil
	}
	return metadata, &rule.Rule{Content: r.Content, Condition: condition}, nil
}
