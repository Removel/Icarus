// Package apperr 提供独立于 HTTP 框架的业务错误与安全映射。
package apperr

import (
	"context"
	"errors"

	"gorm.io/gorm"
)

const (
	CodeInvalidArgument    = 100001
	CodeMissingArgument    = 100002
	CodeInvalidRequestBody = 100003
	CodeResourceNotFound   = 100004
	CodeResourceConflict   = 100005
	CodeMemoryNotFound     = 200001
	CodeInternalError      = 900001
	CodeServiceUnavailable = 900002
	CodeOperationTimeout   = 900003
	CodeDatabaseError      = 900004
	CodeDocumentStoreError = 900006
)

var (
	ErrCompensationIncomplete = errors.New("document compensation incomplete")
	ErrDocumentStore          = errors.New("document store error")
	ErrDocumentConflict       = errors.New("document already exists")
	ErrDocumentTooLarge       = errors.New("document exceeds size limit")
	ErrInvalidDocumentPath    = errors.New("invalid document path")
)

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
			return code, message, details, code == CodeInternalError || code == CodeDatabaseError || code == CodeDocumentStoreError
		}
		if structured.Cause != nil {
			code, message, _, internal = Resolve(structured.Cause, notFoundCode)
			return code, message, details, internal
		}
	}

	switch {
	case errors.Is(err, ErrCompensationIncomplete):
		return CodeDocumentStoreError, "知识文档存储异常", details, true
	case errors.Is(err, gorm.ErrRecordNotFound):
		return notFoundCode, "资源不存在", details, false
	case errors.Is(err, gorm.ErrInvalidData), errors.Is(err, gorm.ErrEmptySlice),
		errors.Is(err, ErrInvalidDocumentPath), errors.Is(err, ErrDocumentTooLarge):
		return CodeInvalidArgument, "参数错误", details, false
	case errors.Is(err, gorm.ErrInvalidDB):
		return CodeServiceUnavailable, "未配置数据服务", details, false
	case errors.Is(err, gorm.ErrDuplicatedKey), errors.Is(err, gorm.ErrForeignKeyViolated), errors.Is(err, ErrDocumentConflict):
		return CodeResourceConflict, "资源冲突", details, false
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return CodeOperationTimeout, "操作超时或已取消", details, false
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
	case CodeServiceUnavailable:
		return "未配置数据服务"
	case CodeOperationTimeout:
		return "操作超时或已取消"
	case CodeDatabaseError:
		return "数据存储服务异常"
	case CodeDocumentStoreError:
		return "知识文档存储异常"
	default:
		return "服务内部错误"
	}
}
