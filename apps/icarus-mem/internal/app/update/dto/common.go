// Package dto 定义更新编排与生命周期维护接口的请求解码、校验与安全错误模型。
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
	"github.com/pgvector/pgvector-go"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

// UpdateIssue 使用调用方字段路径与零基索引定位问题，不暴露 SQL 或内部路径。
type UpdateIssue struct {
	ObjectType string `json:"object_type"`
	Index      *int   `json:"index,omitempty"`
	Path       string `json:"path"`
	Reason     string `json:"reason"`
	Suggestion string `json:"suggestion,omitempty"`
}

// UpdateError 只序列化脱敏后的错误详情，Cause 保留在内部日志链路中。
type UpdateError struct {
	Stage   string        `json:"stage"`
	Outcome string        `json:"outcome"`
	Issues  []UpdateIssue `json:"issues"`
	IDs     []uuid.UUID   `json:"ids,omitempty"`
	Cause   error         `json:"-"`
}

func (e *UpdateError) Error() string {
	return fmt.Sprintf("update %s: %v", e.Stage, e.Cause)
}

func (e *UpdateError) Unwrap() error { return e.Cause }

// MemoryUpdateFields 承载 4 类记忆通用的显式部分更新字段（不含 kind/use_count/last_used_at 等受保护字段）。
type MemoryUpdateFields struct {
	Status      *string         `json:"status"`
	Tier        *string         `json:"tier"`
	Importance  *float32        `json:"importance"`
	SourceTrust *float32        `json:"source_trust"`
	Source      *string         `json:"source"`
	SourceRef   json.RawMessage `json:"source_ref"`
	DecayDays   json.RawMessage `json:"decay_days"`
	Embedding   json.RawMessage `json:"embedding"`
}

func (m MemoryUpdateFields) extract(objectType string, index *int, issues *[]UpdateIssue) map[string]any {
	fields := make(map[string]any)
	add := func(subPath, reason, suggestion string) {
		*issues = append(*issues, UpdateIssue{
			ObjectType: objectType,
			Index:      index,
			Path:       prefixPath(index, subPath),
			Reason:     reason,
			Suggestion: suggestion,
		})
	}
	if m.Status != nil {
		switch *m.Status {
		case "active", "archived":
			fields["status"] = *m.Status
		case "deleted":
			add("status", "PATCH 不允许将 status 设为 deleted", "软删除请调用对应的 DELETE 接口")
		default:
			add("status", "status 仅支持 active 或 archived", "传入 active 或 archived")
		}
	}
	if m.Tier != nil {
		switch *m.Tier {
		case "short", "mid", "long":
			fields["tier"] = *m.Tier
		default:
			add("tier", "tier 仅支持 short、mid 或 long", "传入 short、mid 或 long")
		}
	}
	if m.Importance != nil {
		if !(*m.Importance >= 0 && *m.Importance <= 1) {
			add("importance", "importance 必须是 0 到 1 的有限数值", "填写 0 到 1 之间的评分")
		} else {
			fields["importance"] = *m.Importance
		}
	}
	if m.SourceTrust != nil {
		if !(*m.SourceTrust >= 0 && *m.SourceTrust <= 1) {
			add("source_trust", "source_trust 必须是 0 到 1 的有限数值", "填写 0 到 1 之间的可信度")
		} else {
			fields["source_trust"] = *m.SourceTrust
		}
	}
	if m.Source != nil {
		if strings.TrimSpace(*m.Source) == "" || strings.ContainsRune(*m.Source, 0) {
			add("source", "source 必须是非空白且不含 NUL 的字符串", "填写有效的来源类别")
		} else {
			fields["source"] = strings.TrimSpace(*m.Source)
		}
	}
	if len(m.SourceRef) > 0 {
		var val *string
		if err := json.Unmarshal(m.SourceRef, &val); err != nil {
			add("source_ref", "source_ref 必须是字符串或 null", "传入字符串或 null")
		} else if val != nil {
			if strings.ContainsRune(*val, 0) {
				add("source_ref", "source_ref 不能包含 NUL 字符", "移除 NUL 字符")
			} else {
				fields["source_ref"] = *val
			}
		} else {
			fields["source_ref"] = nil
		}
	}
	if len(m.DecayDays) > 0 {
		if err := memory.ValidateDecayDays(m.DecayDays); err != nil {
			add("decay_days", err.Error(), "传入有限正数，或 null 表示不衰减")
		} else {
			var val *float32
			_ = json.Unmarshal(m.DecayDays, &val)
			if val == nil {
				fields["decay_days"] = nil
			} else {
				fields["decay_days"] = *val
			}
		}
	}
	if len(m.Embedding) > 0 {
		if err := memory.ValidateEmbedding(m.Embedding); err != nil {
			add("embedding", err.Error(), "传入有限数值的非空数组或 null")
		} else {
			var vec []float32
			_ = json.Unmarshal(m.Embedding, &vec)
			if vec == nil {
				fields["embedding"] = nil
			} else {
				fields["embedding"] = pgvector.NewVector(vec)
			}
		}
	}
	return fields
}

// ParseUpdateID 校验路径参数 id 为非零合法 UUID。
func ParseUpdateID(objectType, raw string) (uuid.UUID, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsRune(raw, 0) {
		return uuid.Nil, InvalidArgError(objectType, nil, "id", "必须提供非空的合法 UUID", "传入有效的非零 UUID 路径参数", gorm.ErrInvalidData)
	}
	parsed, err := uuid.Parse(trimmed)
	if err != nil || parsed == uuid.Nil {
		return uuid.Nil, InvalidArgError(objectType, nil, "id", "id 必须是有效的非零 UUID", "传入有效的非零 UUID 路径参数", gorm.ErrInvalidData)
	}
	return parsed, nil
}

// DecodeStrictJSONObject 严格解码单个 JSON 对象，拒绝未知字段和尾随内容。
func DecodeStrictJSONObject(data []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if trailing := dec.Decode(&extra); !errors.Is(trailing, io.EOF) {
		return errors.New("请求体必须只包含一个 JSON 对象")
	}
	return nil
}

// DecodeSingleObject 从 io.Reader 严格解码单个 JSON 对象，区分空请求体 (100002) 与格式/未知字段错误 (100003)。
func DecodeSingleObject(objectType string, reader io.Reader, dst any) error {
	if reader == nil {
		return MissingArgError(objectType, "", "缺少 JSON 请求体", io.EOF)
	}
	raw, err := io.ReadAll(reader)
	if err != nil {
		return DecodeBodyError(objectType, "", "读取请求体失败", err)
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return MissingArgError(objectType, "", "缺少 JSON 请求体", io.EOF)
	}
	if trimmed[0] != '{' {
		return DecodeBodyError(objectType, "", "请求体必须是 JSON 对象", errors.New("expected json object"))
	}
	if err := DecodeStrictJSONObject(trimmed, dst); err != nil {
		return DecodeBodyError(objectType, decodeJSONErrorField(err), "请求体格式错误或存在未知字段", err)
	}
	return nil
}

// DecodeBatchItems 解码批量更新的 {"items": [...]}，校验必填、非 null、长度 1..100。
func DecodeBatchItems(objectType string, reader io.Reader) ([]json.RawMessage, error) {
	var root struct {
		Items json.RawMessage `json:"items"`
	}
	if err := DecodeSingleObject(objectType, reader, &root); err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(root.Items)
	if len(trimmed) == 0 {
		return nil, MissingArgError(objectType, "items", "缺少必填字段 items", gorm.ErrInvalidData)
	}
	if bytes.Equal(trimmed, []byte("null")) {
		return nil, InvalidArgError(objectType, nil, "items", "items 不能为 null", "传入 1 到 100 个更新项组成的数组", gorm.ErrInvalidData)
	}
	var elems []json.RawMessage
	if err := json.Unmarshal(trimmed, &elems); err != nil {
		return nil, InvalidArgError(objectType, nil, "items", "items 必须是 JSON 对象数组", "传入 1 到 100 个更新项组成的数组", err)
	}
	if len(elems) == 0 || len(elems) > 100 {
		return nil, InvalidArgError(objectType, nil, "items", "items 长度必须在 1 到 100 之间", "调整批量更新数量后重试", gorm.ErrInvalidData)
	}
	return elems, nil
}

func decodeBatchItemID(objectType string, index int, rawID string, seen map[uuid.UUID]int) (uuid.UUID, *UpdateIssue) {
	idx := index
	path := fmt.Sprintf("items[%d].id", index)
	trimmed := strings.TrimSpace(rawID)
	if trimmed == "" || strings.ContainsRune(rawID, 0) {
		return uuid.Nil, &UpdateIssue{ObjectType: objectType, Index: &idx, Path: path, Reason: "必须提供有效的非零 UUID", Suggestion: "为每个更新项提供有效的 id"}
	}
	parsed, err := uuid.Parse(trimmed)
	if err != nil || parsed == uuid.Nil {
		return uuid.Nil, &UpdateIssue{ObjectType: objectType, Index: &idx, Path: path, Reason: "id 必须是有效的非零 UUID", Suggestion: "提供有效的 UUID"}
	}
	if firstIdx, dup := seen[parsed]; dup {
		return uuid.Nil, &UpdateIssue{ObjectType: objectType, Index: &idx, Path: path, Reason: fmt.Sprintf("与 items[%d].id 重复", firstIdx), Suggestion: "同一批次内不允许重复更新同一个 ID"}
	}
	seen[parsed] = index
	return parsed, nil
}

func decodeBatchElementStrict(objectType string, index int, raw json.RawMessage, dst any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		idx := index
		return &apperr.Error{
			Code: apperr.CodeInvalidRequestBody, Message: "请求体格式错误", Cause: errors.New("expected json object"),
			Details: &UpdateError{
				Stage: "decode", Outcome: "not_applied", Cause: errors.New("expected json object"),
				Issues: []UpdateIssue{{ObjectType: objectType, Index: &idx, Path: fmt.Sprintf("items[%d]", index), Reason: "更新项必须是 JSON 对象"}},
			},
		}
	}
	if err := DecodeStrictJSONObject(trimmed, dst); err != nil {
		idx := index
		sub := decodeJSONErrorField(err)
		path := fmt.Sprintf("items[%d]", index)
		if sub != "" {
			path += "." + sub
		}
		return &apperr.Error{
			Code: apperr.CodeInvalidRequestBody, Message: "请求体格式错误", Cause: err,
			Details: &UpdateError{
				Stage: "decode", Outcome: "not_applied", Cause: err,
				Issues: []UpdateIssue{{ObjectType: objectType, Index: &idx, Path: path, Reason: "更新项格式错误或存在未知字段"}},
			},
		}
	}
	return nil
}

func decodeUUIDList(objectType, fieldPath string, raw json.RawMessage) ([]uuid.UUID, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, MissingArgError(objectType, fieldPath, "缺少必填字段 "+fieldPath, gorm.ErrInvalidData)
	}
	if bytes.Equal(trimmed, []byte("null")) {
		return nil, InvalidArgError(objectType, nil, fieldPath, fieldPath+" 不能为 null", "传入 1 到 100 个非零 UUID 的数组", gorm.ErrInvalidData)
	}
	var elems []json.RawMessage
	if err := json.Unmarshal(trimmed, &elems); err != nil {
		return nil, InvalidArgError(objectType, nil, fieldPath, fieldPath+" 必须是 UUID 字符串数组", "传入 1 到 100 个非零 UUID 的数组", err)
	}
	if len(elems) == 0 || len(elems) > 100 {
		return nil, InvalidArgError(objectType, nil, fieldPath, fieldPath+" 长度必须在 1 到 100 之间", "调整数量后重试", gorm.ErrInvalidData)
	}
	ids := make([]uuid.UUID, 0, len(elems))
	seen := make(map[uuid.UUID]int, len(elems))
	for i, elem := range elems {
		idx := i
		path := fmt.Sprintf("%s[%d]", fieldPath, i)
		t := bytes.TrimSpace(elem)
		if bytes.Equal(t, []byte("null")) {
			return nil, InvalidArgError(objectType, &idx, path, "UUID 元素不能为 null", "传入有效的非零 UUID", gorm.ErrInvalidData)
		}
		var s string
		if err := json.Unmarshal(t, &s); err != nil || strings.ContainsRune(s, 0) {
			return nil, InvalidArgError(objectType, &idx, path, "UUID 元素必须是有效字符串", "传入有效的非零 UUID", gorm.ErrInvalidData)
		}
		parsed, err := uuid.Parse(strings.TrimSpace(s))
		if err != nil || parsed == uuid.Nil {
			return nil, InvalidArgError(objectType, &idx, path, "必须是有效的非零 UUID", "传入有效的非零 UUID", gorm.ErrInvalidData)
		}
		if first, dup := seen[parsed]; dup {
			return nil, InvalidArgError(objectType, &idx, path, fmt.Sprintf("与 %s[%d] 重复", fieldPath, first), "移除重复 ID 后重试", gorm.ErrInvalidData)
		}
		seen[parsed] = i
		ids = append(ids, parsed)
	}
	return ids, nil
}

func extractNullableTrimmedString(raw json.RawMessage, objectType string, index *int, path string, allowBlank bool, issues *[]UpdateIssue) (any, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	var val *string
	if err := json.Unmarshal(raw, &val); err != nil {
		*issues = append(*issues, UpdateIssue{ObjectType: objectType, Index: index, Path: prefixPath(index, path), Reason: path + " 必须是字符串或 null"})
		return nil, false
	}
	if val == nil {
		return nil, true
	}
	if strings.ContainsRune(*val, 0) {
		*issues = append(*issues, UpdateIssue{ObjectType: objectType, Index: index, Path: prefixPath(index, path), Reason: path + " 不能包含 NUL 字符"})
		return nil, false
	}
	if !allowBlank && strings.TrimSpace(*val) == "" {
		*issues = append(*issues, UpdateIssue{ObjectType: objectType, Index: index, Path: prefixPath(index, path), Reason: path + " 不能为空白字符串"})
		return nil, false
	}
	return strings.TrimSpace(*val), true
}

func extractNonNullNonBlankString(ptr *string, objectType string, index *int, path string, issues *[]UpdateIssue) (string, bool) {
	if ptr == nil {
		return "", false
	}
	if strings.ContainsRune(*ptr, 0) || strings.TrimSpace(*ptr) == "" {
		*issues = append(*issues, UpdateIssue{ObjectType: objectType, Index: index, Path: prefixPath(index, path), Reason: path + " 必须是非空白且不含 NUL 的字符串"})
		return "", false
	}
	return strings.TrimSpace(*ptr), true
}

func prefixPath(index *int, sub string) string {
	if index == nil {
		return sub
	}
	if sub == "" {
		return fmt.Sprintf("items[%d]", *index)
	}
	return fmt.Sprintf("items[%d].%s", *index, sub)
}

func MissingArgError(objectType, path, reason string, cause error) error {
	det := &UpdateError{
		Stage: "decode", Outcome: "not_applied", Cause: cause,
		Issues: []UpdateIssue{{ObjectType: objectType, Path: path, Reason: reason, Suggestion: "按接口契约提供必要请求字段"}},
	}
	return apperr.WithDetails(apperr.New(apperr.CodeMissingArgument, "缺少必要参数", cause), det)
}

func DecodeBodyError(objectType, path, reason string, cause error) error {
	det := &UpdateError{
		Stage: "decode", Outcome: "not_applied", Cause: cause,
		Issues: []UpdateIssue{{ObjectType: objectType, Path: path, Reason: reason, Suggestion: "检查 JSON 格式并移除不支持或只读的字段"}},
	}
	return apperr.WithDetails(apperr.New(apperr.CodeInvalidRequestBody, "请求体格式错误", cause), det)
}

func InvalidArgError(objectType string, index *int, path, reason, suggestion string, cause error) error {
	det := &UpdateError{
		Stage: "validate", Outcome: "not_applied", Cause: cause,
		Issues: []UpdateIssue{{ObjectType: objectType, Index: index, Path: path, Reason: reason, Suggestion: suggestion}},
	}
	return apperr.WithDetails(apperr.New(apperr.CodeInvalidArgument, "参数错误", cause), det)
}

func ValidationIssuesError(issues []UpdateIssue, cause error) error {
	det := &UpdateError{Stage: "validate", Outcome: "not_applied", Issues: issues, Cause: cause}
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
