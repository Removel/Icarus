// Package dto 定义删除编排接口的请求校验、安全错误详情与响应模型。
package dto

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
)

// DeleteIssue 使用调用方的字段路径和零基下标定位删除校验或执行问题，不暴露 SQL 或内部路径。
type DeleteIssue struct {
	ObjectType string `json:"object_type"`
	Index      *int   `json:"index,omitempty"`
	Path       string `json:"path"`
	Reason     string `json:"reason"`
	Suggestion string `json:"suggestion,omitempty"`
}

// DeleteError 只将脱敏详情序列化；Cause 保留内部错误链用于日志与业务码映射。
type DeleteError struct {
	Stage   string        `json:"stage"`
	Outcome string        `json:"outcome"`
	Issues  []DeleteIssue `json:"issues"`
	IDs     []uuid.UUID   `json:"ids,omitempty"`
	Cause   error         `json:"-"`
}

func (e *DeleteError) Error() string {
	return fmt.Sprintf("delete %s: %v", e.Stage, e.Cause)
}

func (e *DeleteError) Unwrap() error { return e.Cause }

// BrokenEvolutionLink 描述被删除节点直接断开的 evolution 边摘要。
type BrokenEvolutionLink struct {
	ID          uuid.UUID `json:"id"`
	FromRef     uuid.UUID `json:"from_ref"`
	ToRef       uuid.UUID `json:"to_ref"`
	Description string    `json:"description"`
}

// DeleteResponse 统一单条与批量软/硬删除的成功返回结构。
type DeleteResponse struct {
	DeletedIDs           []uuid.UUID           `json:"deleted_ids"`
	CascadedLinkIDs      []uuid.UUID           `json:"cascaded_link_ids"`
	BrokenEvolutionLinks []BrokenEvolutionLink `json:"broken_evolution_links"`
	DocumentRevision     string                `json:"document_revision,omitempty"`
}

// ParseDeleteID 校验路径参数 id 为非零合法 UUID。
func ParseDeleteID(objectType, raw string) (uuid.UUID, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsRune(raw, 0) {
		return uuid.Nil, invalidArgError(objectType, nil, "id", "必须提供非空的合法 UUID", "传入有效的非零 UUID 路径参数", gorm.ErrInvalidData)
	}
	parsed, err := uuid.Parse(trimmed)
	if err != nil || parsed == uuid.Nil {
		return uuid.Nil, invalidArgError(objectType, nil, "id", "id 必须是有效的非零 UUID", "传入有效的非零 UUID 路径参数", gorm.ErrInvalidData)
	}
	return parsed, nil
}

// DecodeDeleteBatchIDs 严格解码批量删除请求中的 ids 数组，区分缺失字段、null、空数组、超限与批内重复。
func DecodeDeleteBatchIDs(objectType string, reader io.Reader) ([]uuid.UUID, error) {
	if reader == nil {
		return nil, missingArgError(objectType, "", "缺少 JSON 请求体", io.EOF)
	}
	decoder := json.NewDecoder(reader)
	var root json.RawMessage
	if err := decoder.Decode(&root); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, missingArgError(objectType, "", "缺少 JSON 请求体", err)
		}
		return nil, decodeBodyError(objectType, "", "请求体 JSON 语法错误", err)
	}
	var extra any
	if trailing := decoder.Decode(&extra); !errors.Is(trailing, io.EOF) {
		return nil, decodeBodyError(objectType, "", "请求体必须只包含一个 JSON 对象", errors.New("trailing json content"))
	}
	trimmedRoot := bytes.TrimSpace(root)
	if len(trimmedRoot) == 0 || trimmedRoot[0] != '{' {
		return nil, decodeBodyError(objectType, "", "请求体必须是 JSON 对象", errors.New("expected json object"))
	}

	var payload struct {
		IDs json.RawMessage `json:"ids"`
	}
	objDec := json.NewDecoder(bytes.NewReader(trimmedRoot))
	objDec.DisallowUnknownFields()
	if err := objDec.Decode(&payload); err != nil {
		return nil, decodeBodyError(objectType, decodeJSONErrorField(err), "请求体格式错误或存在未知字段", err)
	}

	rawIDs := bytes.TrimSpace(payload.IDs)
	if len(rawIDs) == 0 {
		return nil, missingArgError(objectType, "ids", "缺少必填字段 ids", gorm.ErrInvalidData)
	}
	if bytes.Equal(rawIDs, []byte("null")) {
		return nil, invalidArgError(objectType, nil, "ids", "ids 不能为 null", "传入包含 1 到 100 个非零 UUID 的数组", gorm.ErrInvalidData)
	}

	var elems []json.RawMessage
	if err := json.Unmarshal(rawIDs, &elems); err != nil {
		return nil, invalidArgError(objectType, nil, "ids", "ids 必须是 UUID 字符串数组", "传入包含 1 到 100 个非零 UUID 的数组", err)
	}
	if len(elems) == 0 || len(elems) > 100 {
		return nil, invalidArgError(objectType, nil, "ids", "ids 长度必须在 1 到 100 之间", "调整批量删除数量后重试", gorm.ErrInvalidData)
	}

	ids := make([]uuid.UUID, 0, len(elems))
	seen := make(map[uuid.UUID]int, len(elems))
	for i, elem := range elems {
		idx := i
		path := fmt.Sprintf("ids[%d]", i)
		trimmedElem := bytes.TrimSpace(elem)
		if bytes.Equal(trimmedElem, []byte("null")) {
			return nil, invalidArgError(objectType, &idx, path, "ids 元素不能为 null", "提供有效的非零 UUID 字符串", gorm.ErrInvalidData)
		}
		var rawStr string
		if err := json.Unmarshal(trimmedElem, &rawStr); err != nil {
			return nil, invalidArgError(objectType, &idx, path, "ids 元素必须是 UUID 字符串", "提供有效的非零 UUID 字符串", err)
		}
		if strings.ContainsRune(rawStr, 0) {
			return nil, invalidArgError(objectType, &idx, path, "UUID 不能包含 NUL 字符", "提供有效的非零 UUID 字符串", gorm.ErrInvalidData)
		}
		parsed, err := uuid.Parse(strings.TrimSpace(rawStr))
		if err != nil || parsed == uuid.Nil {
			return nil, invalidArgError(objectType, &idx, path, "ids 元素必须是有效的非零 UUID", "提供有效的非零 UUID 字符串", gorm.ErrInvalidData)
		}
		if firstIdx, exists := seen[parsed]; exists {
			return nil, invalidArgError(objectType, &idx, path, fmt.Sprintf("与 ids[%d] 重复", firstIdx), "移除批内重复 ID 后重试", gorm.ErrInvalidData)
		}
		seen[parsed] = i
		ids = append(ids, parsed)
	}
	return ids, nil
}

func missingArgError(objectType, path, reason string, cause error) error {
	det := &DeleteError{
		Stage: "decode", Outcome: "not_applied", Cause: cause,
		Issues: []DeleteIssue{{ObjectType: objectType, Path: path, Reason: reason, Suggestion: "按接口契约提供 JSON 请求体与 ids 数组"}},
	}
	return apperr.WithDetails(apperr.New(apperr.CodeMissingArgument, "缺少必要参数", cause), det)
}

func decodeBodyError(objectType, path, reason string, cause error) error {
	det := &DeleteError{
		Stage: "decode", Outcome: "not_applied", Cause: cause,
		Issues: []DeleteIssue{{ObjectType: objectType, Path: path, Reason: reason, Suggestion: "仅提供包含 ids 数组的合法 JSON 对象"}},
	}
	return apperr.WithDetails(apperr.New(apperr.CodeInvalidRequestBody, "请求体格式错误", cause), det)
}

func invalidArgError(objectType string, index *int, path, reason, suggestion string, cause error) error {
	det := &DeleteError{
		Stage: "validate", Outcome: "not_applied", Cause: cause,
		Issues: []DeleteIssue{{ObjectType: objectType, Index: index, Path: path, Reason: reason, Suggestion: suggestion}},
	}
	return apperr.WithDetails(apperr.New(apperr.CodeInvalidArgument, "参数错误", cause), det)
}

func decodeJSONErrorField(err error) string {
	var typeError *json.UnmarshalTypeError
	if errors.As(err, &typeError) {
		return typeError.Field
	}
	if quoted, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		field, _ := strconv.Unquote(quoted)
		return field
	}
	return ""
}
