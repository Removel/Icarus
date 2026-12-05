// Package handler 提供面向记忆、主题、关系更新及生命周期维护的 HTTP 接口。
package handler

import (
	"errors"
	"io"
	"net/http"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/update/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
)

type knowledgeUploadWriter struct{ io.Writer }

func (w knowledgeUploadWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if err != nil {
		err = errors.Join(apperr.ErrDocumentStore, err)
	}
	return n, err
}

func copyKnowledgeUpload(dst io.Writer, src io.Reader, maxFileBytes int64) error {
	n, err := io.Copy(knowledgeUploadWriter{dst}, io.LimitReader(src, maxFileBytes+1))
	if err != nil {
		code := apperr.CodeInvalidRequestBody
		if errors.Is(err, apperr.ErrDocumentStore) {
			code = apperr.CodeDocumentStoreError
		}
		return knowledgeDecodeError(code, "file", err)
	}
	if n > maxFileBytes {
		return knowledgeDecodeError(apperr.CodeInvalidArgument, "file", apperr.ErrDocumentTooLarge)
	}
	return nil
}

func knowledgeDecodeError(code int, path string, cause error) error {
	var maxBytesError *http.MaxBytesError
	if errors.As(cause, &maxBytesError) {
		code = apperr.CodeInvalidArgument
		cause = errors.Join(apperr.ErrDocumentTooLarge, cause)
	}
	message := "更新请求格式错误"
	switch code {
	case apperr.CodeDocumentStoreError:
		message = "知识文档暂存失败"
	case apperr.CodeMissingArgument:
		message = "缺少必要参数"
	case apperr.CodeInvalidArgument:
		message = "参数错误"
	}
	return &apperr.Error{
		Code: code, Message: message, Cause: cause,
		Details: &dto.UpdateError{
			Stage: "decode", Outcome: "not_applied", Cause: cause,
			Issues: []dto.UpdateIssue{{ObjectType: "knowledge", Path: path, Reason: message, Suggestion: "提供合法的 metadata JSON 或大小限制内的上传文件"}},
		},
	}
}
