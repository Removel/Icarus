package dto

import (
	"encoding/json"
	"strings"

	"github.com/lib/pq"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/docstore"
)

// KnowledgeCreateRequest 不接受身份、状态或文档版本，显式路径与省略路径分别处理。
// DecayDays 必须显式提供正数或 null；文档落盘与事务回填由编排层负责。
type KnowledgeCreateRequest struct {
	Title        string          `json:"title"`
	Description  string          `json:"description"`
	Tags         []string        `json:"tags"`
	DocumentPath *string         `json:"document_path"`
	Importance   *float32        `json:"importance"`
	SourceTrust  *float32        `json:"source_trust"`
	Source       string          `json:"source"`
	SourceRef    *string         `json:"source_ref"`
	DecayDays    json.RawMessage `json:"decay_days"`
	Embedding    json.RawMessage `json:"embedding"`
}

type KnowledgeCreateResponse struct {
	Memory    memory.MemoryResponse       `json:"memory"`
	Knowledge knowledge.KnowledgeResponse `json:"knowledge"`
}

func (r KnowledgeCreateRequest) Models() (*memory.Memory, *knowledge.Knowledge, *string, error) {
	issues := make([]CreateIssue, 0)
	add := func(path, reason, suggestion string) {
		issues = append(issues, CreateIssue{ObjectType: "knowledge", Path: path, Reason: reason, Suggestion: suggestion})
	}
	for _, field := range []struct {
		path  string
		value string
	}{
		{"title", r.Title}, {"description", r.Description},
	} {
		if strings.TrimSpace(field.value) == "" {
			add(field.path, "必须提供非空白文本", "填写知识标题和摘要")
		}
		if strings.ContainsRune(field.value, 0) {
			add(field.path, "文本不能包含 NUL 字符", "移除不可存储的 NUL 字符")
		}
	}
	tags := make(pq.StringArray, 0, len(r.Tags))
	seen := make(map[string]bool, len(r.Tags))
	for _, tag := range r.Tags {
		if strings.ContainsRune(tag, 0) {
			add("tags", "标签不能包含 NUL 字符", "移除不可存储的 NUL 字符")
		}
		tag = strings.TrimSpace(tag)
		if tag != "" && !seen[tag] {
			tags = append(tags, tag)
			seen[tag] = true
		}
	}
	var explicitPath *string
	if r.DocumentPath != nil {
		normalized, err := docstore.NormalizePath(*r.DocumentPath)
		if err != nil {
			add("document_path", "必须提供有效的相对文档路径", "省略路径或提供非空且不越界、不占用保留目录的相对路径")
		} else {
			clean := normalized
			explicitPath = &clean
		}
	}
	metadataRequest := memory.MemoryCreateRequest{
		Kind: "knowledge", Tier: "long", Importance: r.Importance, SourceTrust: r.SourceTrust,
		Source: r.Source, SourceRef: r.SourceRef, DecayDays: r.DecayDays, Embedding: r.Embedding,
	}
	issues = append(issues, validateCreateMetadata(metadataRequest)...)
	if len(issues) > 0 {
		return nil, nil, nil, &CreateError{Stage: "validate", Outcome: "not_applied", Issues: issues, Cause: gorm.ErrInvalidData}
	}
	metadata, err := metadataRequest.Model()
	if err != nil {
		return nil, nil, nil, &CreateError{
			Stage: "validate", Outcome: "not_applied", Cause: gorm.ErrInvalidData,
			Issues: []CreateIssue{{ObjectType: "knowledge", Path: "", Reason: "元数据转换失败，请检查评分、衰减与向量格式"}},
		}
	}
	metadata.Status = "active"
	return metadata, &knowledge.Knowledge{Title: strings.TrimSpace(r.Title), Description: strings.TrimSpace(r.Description), Tags: tags}, explicitPath, nil
}
