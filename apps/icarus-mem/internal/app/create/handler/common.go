// Package handler 提供完整记忆创建接口；路由前缀由应用入口统一指定。
package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

func createFailure(c *gin.Context, err error) {
	var failure *dto.CreateError
	if errors.As(err, &failure) {
		response.ServiceFailureWithDetails(c, err, response.CodeResourceNotFound, failure)
		return
	}
	response.ServiceFailure(c, err, response.CodeResourceNotFound)
}

// bindCreateRequest 只接受一个 JSON 对象，拒绝未知字段，避免服务端字段被静默忽略。
func bindCreateRequest(c *gin.Context, request any, objectType string) bool {
	if err := decodeCreateRequest(c.Request.Body, request); err != nil {
		createDecodeFailure(c, err, nil, objectType)
		return false
	}
	return true
}

func decodeCreateRequest(reader io.Reader, request any) error {
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(request); err != nil {
		return err
	}
	var extra any
	if trailing := decoder.Decode(&extra); !errors.Is(trailing, io.EOF) {
		return errors.New("请求体必须只包含一个 JSON 对象")
	}
	return nil
}

func decodeErrorField(err error, defaultPath string) string {
	var typeError *json.UnmarshalTypeError
	if errors.As(err, &typeError) {
		return typeError.Field
	}
	if quoted, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		field, _ := strconv.Unquote(quoted)
		return field
	}
	return defaultPath
}

func createDecodeFailure(c *gin.Context, err error, index *int, objectType string) {
	code, reason := response.CodeInvalidRequestBody, err.Error()
	if errors.Is(err, io.EOF) {
		code, reason = response.CodeMissingArgument, "缺少 JSON 请求体"
	}
	path := decodeErrorField(err, "")
	if index != nil {
		prefix := fmt.Sprintf("items[%d]", *index)
		if path != "" {
			prefix += "." + path
		}
		path = prefix
	}
	response.FailWithDetails(c, code, "创建请求格式错误", &dto.CreateError{
		Stage: "decode", Outcome: "not_applied", Cause: err,
		Issues: []dto.CreateIssue{{ObjectType: objectType, Index: index, Path: path, Reason: reason, Suggestion: "按接口字段提供单个有效 JSON 对象，不要传入身份、状态或层级字段"}},
	})
}

func bindCreateRequestErr(c *gin.Context, request any, objectType string) error {
	if err := decodeCreateRequest(c.Request.Body, request); err != nil {
		return decodeCreateErr(err, nil, objectType)
	}
	return nil
}

func decodeCreateErr(err error, index *int, objectType string) error {
	code, reason := apperr.CodeInvalidRequestBody, err.Error()
	if errors.Is(err, io.EOF) {
		code, reason = apperr.CodeMissingArgument, "缺少 JSON 请求体"
	}
	path := decodeErrorField(err, "")
	if index != nil {
		prefix := fmt.Sprintf("items[%d]", *index)
		if path != "" {
			prefix += "." + path
		}
		path = prefix
	}
	return &apperr.Error{
		Code: code, Message: "创建请求格式错误", Cause: err,
		Details: &dto.CreateError{
			Stage: "decode", Outcome: "not_applied", Cause: err,
			Issues: []dto.CreateIssue{{ObjectType: objectType, Index: index, Path: path, Reason: reason, Suggestion: "按接口字段提供单个有效 JSON 对象，不要传入身份、状态或层级字段"}},
		},
	}
}
