// Package envelope 校验入队及消费时共用的事件结构。
package envelope

import (
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	pb "github.com/Removel/Icarus/apps/backend/services/event/rpc/eventpb"

	"github.com/google/uuid"
)

func Validate(event *pb.IncomingEvent) error {
	if uuid.Validate(event.EventId) != nil || uuid.Validate(event.ServiceId) != nil || !identifier(event.Source) {
		return errors.New("事件或来源标识无效")
	}
	if event.IdentityType != "service" && event.IdentityType != "user" {
		return errors.New("事件身份类型无效")
	}
	if event.Priority != "normal" && event.Priority != "urgent" {
		return errors.New("事件优先级无效")
	}
	if !identifier(event.Sender) || (event.UserId != nil && !identifier(*event.UserId)) {
		return errors.New("发送者或用户标识无效")
	}
	switch event.Kind {
	case "", "observation": // 兼容升级前已经入队的事件。
		if event.WorkspaceKey != nil || event.SessionId != nil || event.SubmissionId != nil || len(event.Resources) != 0 || event.RequestOptions != nil {
			return errors.New("观测事件不能指定聊天参数")
		}
	case "chat":
		if err := validateChat(event); err != nil {
			return err
		}
	default:
		return errors.New("事件种类无效")
	}
	if (strings.TrimSpace(event.Content) == "" && len(event.Resources) == 0) || strings.ContainsRune(event.Content, 0) {
		return errors.New("事件内容无效")
	}
	for k, v := range event.Metadata {
		if strings.ContainsRune(k, 0) || strings.ContainsRune(v, 0) {
			return errors.New("事件元数据不能包含空字符")
		}
	}
	if _, err := time.Parse(time.RFC3339Nano, event.OccurredAt); err != nil {
		return errors.New("事件发生时间应为 RFC 3339 格式")
	}
	return nil
}

var segment = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

func safeSegment(value string) bool {
	return value != "." && value != ".." && segment.MatchString(value)
}

func validateChat(event *pb.IncomingEvent) error {
	if event.Source != "webui" || event.IdentityType != "user" {
		return errors.New("聊天来源无效")
	}
	if !identifier(event.GetWorkspaceKey()) || !safeSegment(event.GetWorkspaceKey()) ||
		!identifier(event.GetSessionId()) || !safeSegment(event.GetSessionId()) || !identifier(event.GetSubmissionId()) {
		return errors.New("聊天需要有效的工作区、会话和提交标识")
	}
	for _, resource := range event.Resources {
		for _, part := range strings.Split(resource.GetResourceId(), "/") {
			if !safeSegment(part) {
				return errors.New("聊天资源引用无效")
			}
		}
	}
	if opts := event.RequestOptions; utf8.RuneCountInString(opts.GetLocalTime()) > 100 || utf8.RuneCountInString(opts.GetTimeZone()) > 100 {
		return errors.New("本地时间或时区过长")
	}
	return nil
}

// ValidateResult 区分非终态、待审批和已完成，避免把投递状态当作处理结果。
func ValidateResult(result *pb.EventResult) error {
	switch result.GetStatus() {
	case "in_progress", "blocked":
		if result.Outcome != nil {
			return errors.New("处理或阻塞中的事件不能包含处理结果")
		}
	case "waiting_approval":
		if result.GetOutcome() != "needs_user" {
			return errors.New("等待审批时处理结果应为 needs_user")
		}
	case "completed":
		switch result.GetOutcome() {
		case "ignored", "silent_noted", "replied", "failed":
		default:
			return errors.New("已完成事件的处理结果无效")
		}
	default:
		return errors.New("处理状态无效")
	}
	for _, id := range []*string{result.ChannelId, result.SessionId, result.TaskId} {
		if id != nil && !identifier(*id) {
			return errors.New("Channel、会话或任务标识无效")
		}
	}
	if a := result.ApprovalRequest; a != nil {
		if result.Status != "waiting_approval" || !strings.EqualFold(a.EventId, result.EventId) || strings.TrimSpace(a.RequestId) == "" {
			return errors.New("审批请求与当前事件不匹配")
		}
	}
	return nil
}

func identifier(s string) bool {
	return strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= 128 && !strings.ContainsRune(s, 0)
}
