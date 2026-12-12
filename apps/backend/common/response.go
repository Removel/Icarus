package common

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-playground/validator/v10"
	"github.com/zeromicro/go-zero/core/breaker"
	"github.com/zeromicro/go-zero/rest/httpx"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// RegisterHTTP 在 REST 服务启动时注册一次，供 goctl 生成的 Handler 使用。
func RegisterHTTP() {
	httpx.SetValidator(requestValidator{NewValidator()})
	httpx.SetErrorHandler(func(err error) (int, any) {
		code, message := requestError(err)
		return http.StatusOK, map[string]any{"code": code, "message": message, "data": nil}
	})
}

func ValidationFailure(err error) (int32, string) {
	var fields validator.ValidationErrors
	if errors.As(err, &fields) {
		for _, field := range fields {
			if field.Tag() == "required" || field.Tag() == "notblank" {
				return 100002, "缺少必要参数"
			}
		}
	}
	return 100001, "参数错误"
}

func requestError(err error) (int32, string) {
	var fields validator.ValidationErrors
	if errors.As(err, &fields) {
		return ValidationFailure(err)
	}
	switch status.Code(err) {
	case codes.Unauthenticated:
		return 100006, "未认证或凭据无效"
	case codes.PermissionDenied:
		return 100007, "无权执行此操作"
	}
	if errors.Is(err, context.DeadlineExceeded) || status.Code(err) == codes.DeadlineExceeded {
		return 900003, "操作超时"
	}
	if _, ok := status.FromError(err); ok || errors.Is(err, breaker.ErrServiceUnavailable) {
		return 900002, "服务暂不可用"
	}
	// go-zero 的解析错误可能包含原始请求体，不能直接返回。
	return 100003, "请求体格式错误"
}
