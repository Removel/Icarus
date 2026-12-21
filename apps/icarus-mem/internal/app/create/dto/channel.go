package dto

import (
	"strings"

	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
)

// ChannelCreateRequest 只接收主题名称与说明，身份与状态由后端确定。
type ChannelCreateRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type ChannelCreateBatchRequest struct {
	Items []ChannelCreateRequest `json:"items"`
}

type ChannelCreateResponse struct {
	Channel channel.ChannelResponse `json:"channel"`
}

type ChannelCreateBatchResponse struct {
	Items []ChannelCreateResponse `json:"items"`
}

func (r ChannelCreateRequest) Model() (*channel.Channel, error) {
	issues := make([]CreateIssue, 0)
	add := func(path, reason, suggestion string) {
		issues = append(issues, CreateIssue{ObjectType: "channel", Path: path, Reason: reason, Suggestion: suggestion})
	}
	if strings.TrimSpace(r.Name) == "" {
		add("name", "必须提供非空白主题名称", "填写清晰的主题名称")
	} else if strings.ContainsRune(r.Name, 0) {
		add("name", "文本不能包含 NUL 字符", "移除不可存储的 NUL 字符")
	}
	if strings.TrimSpace(r.Description) == "" {
		add("description", "必须提供非空白主题说明", "填写主题用途或范围说明")
	} else if strings.ContainsRune(r.Description, 0) {
		add("description", "文本不能包含 NUL 字符", "移除不可存储的 NUL 字符")
	}
	if len(issues) > 0 {
		return nil, &CreateError{Stage: "validate", Outcome: "not_applied", Issues: issues, Cause: gorm.ErrInvalidData}
	}
	return &channel.Channel{
		Name:        strings.TrimSpace(r.Name),
		Description: strings.TrimSpace(r.Description),
		Status:      "active",
	}, nil
}
