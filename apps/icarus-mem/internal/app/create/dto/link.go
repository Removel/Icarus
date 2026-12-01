package dto

import (
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
)

// LinkCreateRequest 定义应用层关系创建入参，身份与状态由后端固定生成。
type LinkCreateRequest struct {
	FromKind    string  `json:"from_kind"`
	FromRef     string  `json:"from_ref"`
	ToKind      string  `json:"to_kind"`
	ToRef       string  `json:"to_ref"`
	Category    string  `json:"category"`
	Description string  `json:"description"`
	Source      string  `json:"source"`
	SourceRef   *string `json:"source_ref"`
}

type LinkCreateBatchRequest struct {
	Items []LinkCreateRequest `json:"items"`
}

type LinkCreateResponse struct {
	Link link.LinkResponse `json:"link"`
}

type LinkCreateBatchResponse struct {
	Items []LinkCreateResponse `json:"items"`
}

func (r LinkCreateRequest) Model() (*link.Link, error) {
	issues := make([]CreateIssue, 0)
	add := func(path, reason, suggestion string) {
		issues = append(issues, CreateIssue{ObjectType: "link", Path: path, Reason: reason, Suggestion: suggestion})
	}

	if r.FromKind != "memory" && r.FromKind != "channel" {
		add("from_kind", "必须提供合法的起点类型", "使用 memory 或 channel")
	}
	if r.ToKind != "memory" && r.ToKind != "channel" {
		add("to_kind", "必须提供合法的终点类型", "使用 memory 或 channel")
	}

	fromID, err := uuid.Parse(strings.TrimSpace(r.FromRef))
	if err != nil || fromID == uuid.Nil {
		add("from_ref", "起点引用必须是有效的非零 UUID", "提供已存在活跃记录的 UUID")
	}
	toID, err := uuid.Parse(strings.TrimSpace(r.ToRef))
	if err != nil || toID == uuid.Nil {
		add("to_ref", "终点引用必须是有效的非零 UUID", "提供已存在活跃记录的 UUID")
	}
	if fromID != uuid.Nil && toID != uuid.Nil && r.FromKind == r.ToKind && fromID == toID {
		add("to_ref", "禁止建立指向自身的自环关系", "选择不同的目标节点建立关系")
	}

	switch r.Category {
	case "related", "identity", "attribute", "evolution", "membership":
	default:
		add("category", "关系类别不合法", "使用 related、identity、attribute、evolution 或 membership")
	}

	if strings.TrimSpace(r.Description) == "" {
		add("description", "必须提供非空白关系说明", "填写该关系的语义说明")
	} else if strings.ContainsRune(r.Description, 0) {
		add("description", "文本不能包含 NUL 字符", "移除不可存储的 NUL 字符")
	}
	if strings.TrimSpace(r.Source) == "" {
		add("source", "必须提供非空白来源类别", "填写实际来源类别")
	} else if strings.ContainsRune(r.Source, 0) {
		add("source", "文本不能包含 NUL 字符", "移除不可存储的 NUL 字符")
	}
	if r.SourceRef != nil && strings.ContainsRune(*r.SourceRef, 0) {
		add("source_ref", "文本不能包含 NUL 字符", "移除不可存储的 NUL 字符")
	}

	if len(issues) > 0 {
		return nil, &CreateError{Stage: "validate", Outcome: "not_applied", Issues: issues, Cause: gorm.ErrInvalidData}
	}

	return &link.Link{
		FromKind:    r.FromKind,
		FromRef:     fromID,
		ToKind:      r.ToKind,
		ToRef:       toID,
		Category:    r.Category,
		Description: strings.TrimSpace(r.Description),
		Status:      "active",
		Source:      strings.TrimSpace(r.Source),
		SourceRef:   r.SourceRef,
	}, nil
}
