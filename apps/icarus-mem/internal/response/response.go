// Package response 提供统一的 JSON 响应，HTTP 状态为 200，业务状态由 code 表达。
package response

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime/debug"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/gin-gonic/gin"
	"github.com/go-playground/validator/v10"
)

const (
	CodeInvalidArgument    = apperr.CodeInvalidArgument
	CodeMissingArgument    = apperr.CodeMissingArgument
	CodeInvalidRequestBody = apperr.CodeInvalidRequestBody
	CodeResourceNotFound   = apperr.CodeResourceNotFound
	CodeResourceConflict    = apperr.CodeResourceConflict
	CodeMemoryNotFound      = apperr.CodeMemoryNotFound
	CodeMemoryStateConflict = apperr.CodeMemoryStateConflict
	CodeMemoryKindMismatch  = apperr.CodeMemoryKindMismatch
	CodeInternalError       = apperr.CodeInternalError
	CodeServiceUnavailable = apperr.CodeServiceUnavailable
	CodeOperationTimeout   = apperr.CodeOperationTimeout
	CodeDatabaseError      = apperr.CodeDatabaseError
	CodeGraphStoreError    = apperr.CodeGraphStoreError
	CodeDocumentStoreError = apperr.CodeDocumentStoreError
)

// Response 是接口通用响应；Code 为 0 表示成功，非零表示业务失败。
type Response struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data"`
	Error   any    `json:"error,omitempty"`
}

// Success 返回 HTTP 200 和成功数据；data 为 nil 时输出 null。
func Success(c *gin.Context, data any) {
	c.JSON(http.StatusOK, Response{
		Code:    0,
		Message: "success",
		Data:    data,
	})
}

// Fail 返回 HTTP 200 和调用方指定的非零业务状态码，不将其用作 HTTP 状态码。
// 响应写出后，调用方应 return；本函数不负责中止 Gin 处理链。
func Fail(c *gin.Context, code int, message string) {
	FailWithDetails(c, code, message, nil)
}

// FailWithDetails 可选附加结构化业务错误，失败结果 data 仍为 null。
func FailWithDetails(c *gin.Context, code int, message string, details any) {
	c.JSON(http.StatusOK, Response{
		Code: code, Message: message, Data: nil, Error: details,
	})
}

// ServiceFailure 统一处理数据访问错误，notFoundCode 由具体接口指定。
// 原始错误只交给 Gin 日志，不暴露数据库连接或 SQL 等内部信息。
func ServiceFailure(c *gin.Context, err error, notFoundCode int) {
	ServiceFailureWithDetails(c, err, notFoundCode, nil)
}

// ServiceFailureWithDetails 复用存储错误映射；details 必须是已脱敏的业务说明。
func ServiceFailureWithDetails(c *gin.Context, err error, notFoundCode int, details any) {
	code, message, resolvedDetails, internal := apperr.Resolve(err, notFoundCode)
	if details == nil {
		details = resolvedDetails
	}
	if internal {
		_ = c.Error(err)
	}
	FailWithDetails(c, code, message, details)
}

// Wrap 将返回错误的处理函数适配为 Gin 处理器，交由中间件统一响应。
func Wrap(h func(*gin.Context) error) gin.HandlerFunc {
	return func(c *gin.Context) {
		if err := h(c); err != nil {
			_ = c.Error(err)
		}
	}
}

// ErrorMiddleware 为未写出响应的最后一个错误生成 JSON，兼容自行响应的旧处理器。
func ErrorMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
		if c.Writer.Written() || len(c.Errors) == 0 {
			return
		}
		code, message, details, _ := apperr.Resolve(c.Errors.Last().Err, apperr.CodeResourceNotFound)
		FailWithDetails(c, code, message, details)
	}
}

// RecoveryMiddleware 记录 panic 并中止处理链，仅在尚未响应时返回安全的内部错误。
func RecoveryMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if rec := recover(); rec != nil {
				_ = c.Error(fmt.Errorf("请求处理异常: %v", rec))
				_, _ = fmt.Fprintf(gin.DefaultErrorWriter, "请求处理异常: %v\n%s", rec, debug.Stack())
				if !c.Writer.Written() {
					Fail(c, apperr.CodeInternalError, "服务内部错误")
				}
				c.Abort()
			}
		}()
		c.Next()
	}
}

// BindFailure 将 Gin 的绑定错误转换为通用业务响应，不返回原始解码错误。
// JSON 请求体绑定传 true；路径、查询参数绑定传 false。调用后仍需 return。
func BindFailure(c *gin.Context, err error, jsonBody bool) {
	var validationErrors validator.ValidationErrors
	if errors.As(err, &validationErrors) {
		for _, field := range validationErrors {
			if field.Tag() == "required" {
				Fail(c, CodeMissingArgument, "缺少必要参数")
				return
			}
		}
		Fail(c, CodeInvalidArgument, "参数错误")
		return
	}
	if errors.Is(err, io.EOF) {
		Fail(c, CodeMissingArgument, "缺少请求体")
		return
	}
	if jsonBody {
		Fail(c, CodeInvalidRequestBody, "请求体格式错误")
		return
	}
	Fail(c, CodeInvalidArgument, "参数错误")
}
