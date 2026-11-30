// Package response 提供统一的 JSON 响应，HTTP 状态为 200，业务状态由 code 表达。
package response

import (
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/go-playground/validator/v10"
	"gorm.io/gorm"
)

const (
	CodeInvalidArgument    = 100001
	CodeMissingArgument    = 100002
	CodeInvalidRequestBody = 100003
	CodeResourceNotFound   = 100004
	CodeResourceConflict   = 100005
	CodeServiceUnavailable = 900002
	CodeOperationTimeout   = 900003
	CodeDatabaseError      = 900004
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
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		FailWithDetails(c, notFoundCode, "资源不存在", details)
	case errors.Is(err, gorm.ErrInvalidData), errors.Is(err, gorm.ErrEmptySlice):
		FailWithDetails(c, CodeInvalidArgument, "参数错误", details)
	case errors.Is(err, gorm.ErrInvalidDB):
		FailWithDetails(c, CodeServiceUnavailable, "未配置数据服务", details)
	case errors.Is(err, gorm.ErrDuplicatedKey), errors.Is(err, gorm.ErrForeignKeyViolated):
		FailWithDetails(c, CodeResourceConflict, "资源冲突", details)
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		FailWithDetails(c, CodeOperationTimeout, "操作超时或已取消", details)
	default:
		_ = c.Error(err)
		FailWithDetails(c, CodeDatabaseError, "数据存储服务异常", details)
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
