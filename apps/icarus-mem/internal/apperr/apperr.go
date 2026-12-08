// Package apperr 提供独立于 HTTP 框架的业务错误与安全映射。
package apperr

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
)

const (
	CodeInvalidArgument     = 100001
	CodeMissingArgument     = 100002
	CodeInvalidRequestBody  = 100003
	CodeResourceNotFound    = 100004
	CodeResourceConflict    = 100005
	CodeMemoryNotFound      = 200001
	CodeMemoryStateConflict = 200002
	CodeMemoryKindMismatch  = 200003
	CodeInternalError       = 900001
	CodeServiceUnavailable  = 900002
	CodeOperationTimeout    = 900003
	CodeDatabaseError       = 900004
	CodeGraphStoreError     = 900005
	CodeDocumentStoreError  = 900006
)

var (
	ErrCompensationIncomplete = errors.New("document compensation incomplete")
	ErrDocumentStore          = errors.New("document store error")
	ErrDocumentConflict       = errors.New("document already exists")
	ErrDocumentTooLarge       = errors.New("document exceeds size limit")
	ErrInvalidDocumentPath    = errors.New("invalid document path")
	ErrGraphStore             = errors.New("graph store error")
	ErrGraphNotFound          = errors.New("graph record not found")
	ErrGraphConflict          = errors.New("graph constraint conflict")
	ErrInvalidGraphIdentifier = errors.New("invalid graph identifier")
)

// WriteResultDetails 区分 PG 保存结果与后续图写结果；ID 仅用于核对。
type WriteResultDetails struct {
	Stage        string      `json:"stage"`
	Outcome      string      `json:"outcome"`
	PGOutcome    string      `json:"pg_outcome"`
	GraphOutcome string      `json:"graph_outcome"`
	MemoryIDs    []uuid.UUID `json:"memory_ids,omitempty"`
	ChannelIDs   []uuid.UUID `json:"channel_ids,omitempty"`
	LinkIDs      []uuid.UUID `json:"link_ids,omitempty"`
	Suggestion   string      `json:"suggestion"`
}

// GraphWriteFailure 不把图失败伪装成已提交 PG 的回滚。
func GraphWriteFailure(cause error, memoryIDs, channelIDs, linkIDs []uuid.UUID) error {
	return &Error{Code: CodeGraphStoreError, Message: "PG 已保存，图同步失败或结果尚未确认，请勿重复提交原写入请求", Cause: cause,
		Details: &WriteResultDetails{Stage: "sync_graph", Outcome: "pg_committed", PGOutcome: "committed", GraphOutcome: "unknown", MemoryIDs: memoryIDs, ChannelIDs: channelIDs, LinkIDs: linkIDs, Suggestion: "按返回 ID 核对 PG 与图状态，勿重复提交原写入请求"}}
}

// Error 携带业务码、安全文案、已脱敏详情与内部错误原因。
type Error struct {
	Code    int
	Message string
	Details any
	Cause   error
}

func (e *Error) Error() string {
	if e.Message != "" {
		return e.Message
	}
	if e.Cause != nil {
		return e.Cause.Error()
	}
	return defaultMessage(e.Code)
}

// Unwrap 保留 errors.Is 和 errors.As 对底层错误的访问。
func (e *Error) Unwrap() error { return e.Cause }

// New 创建业务错误；message 应为可安全返回给调用方的文案。
func New(code int, message string, cause error) *Error {
	return &Error{Code: code, Message: message, Cause: cause}
}

// WithDetails 附加已脱敏详情，不改变底层错误的业务映射。
func WithDetails(err error, details any) error {
	return &Error{Details: details, Cause: err}
}

// Resolve 将错误链转换为稳定业务码与安全文案，不返回底层诊断信息。
func Resolve(err error, notFoundCode int) (code int, message string, details any, internal bool) {
	var structured *Error
	if errors.As(err, &structured) {
		details = structured.Details
		if structured.Code != 0 {
			code, message = structured.Code, structured.Message
			if message == "" {
				message = defaultMessage(code)
			}
			return code, message, details, code == CodeInternalError || code == CodeDatabaseError || code == CodeGraphStoreError || code == CodeDocumentStoreError
		}
		if structured.Cause != nil {
			code, message, _, internal = Resolve(structured.Cause, notFoundCode)
			return code, message, details, internal
		}
	}

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && (pgErr.Code == "23505" || pgErr.Code == "23503") {
		return CodeResourceConflict, "资源冲突", details, false
	}

	switch {
	case errors.Is(err, ErrCompensationIncomplete):
		return CodeDocumentStoreError, "知识文档存储异常", details, true
	case errors.Is(err, gorm.ErrRecordNotFound), errors.Is(err, ErrGraphNotFound):
		return notFoundCode, "资源不存在", details, false
	case errors.Is(err, gorm.ErrInvalidData), errors.Is(err, gorm.ErrEmptySlice),
		errors.Is(err, ErrInvalidDocumentPath), errors.Is(err, ErrDocumentTooLarge), errors.Is(err, ErrInvalidGraphIdentifier):
		return CodeInvalidArgument, "参数错误", details, false
	case errors.Is(err, gorm.ErrInvalidDB):
		return CodeServiceUnavailable, "未配置数据服务", details, false
	case errors.Is(err, gorm.ErrDuplicatedKey), errors.Is(err, gorm.ErrForeignKeyViolated), errors.Is(err, ErrDocumentConflict), errors.Is(err, ErrGraphConflict):
		return CodeResourceConflict, "资源冲突", details, false
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return CodeOperationTimeout, "操作超时或已取消", details, false
	case errors.Is(err, ErrGraphStore):
		return CodeGraphStoreError, "关系查询服务异常", details, true
	case errors.Is(err, ErrDocumentStore):
		return CodeDocumentStoreError, "知识文档存储异常", details, true
	default:
		return CodeDatabaseError, "数据存储服务异常", details, true
	}
}

func defaultMessage(code int) string {
	switch code {
	case CodeInvalidArgument:
		return "参数错误"
	case CodeMissingArgument:
		return "缺少必要参数"
	case CodeInvalidRequestBody:
		return "请求体格式错误"
	case CodeResourceNotFound:
		return "资源不存在"
	case CodeResourceConflict:
		return "资源冲突"
	case CodeMemoryNotFound:
		return "记忆不存在"
	case CodeMemoryStateConflict:
		return "当前记忆状态不允许此操作"
	case CodeMemoryKindMismatch:
		return "记忆类型不匹配"
	case CodeServiceUnavailable:
		return "未配置数据服务"
	case CodeOperationTimeout:
		return "操作超时或已取消"
	case CodeDatabaseError:
		return "数据存储服务异常"
	case CodeGraphStoreError:
		return "关系查询服务异常"
	case CodeDocumentStoreError:
		return "知识文档存储异常"
	default:
		return "服务内部错误"
	}
}
