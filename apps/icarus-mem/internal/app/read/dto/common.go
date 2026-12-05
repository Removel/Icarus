// Package dto 定义读取、浅召回、统一检索及图谱查询接口的请求校验与响应模型。
package dto

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/pgvector/pgvector-go"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

type ReadIssue struct {
	ObjectType string `json:"object_type"`
	Index      *int   `json:"index,omitempty"`
	Path       string `json:"path"`
	Reason     string `json:"reason"`
	Suggestion string `json:"suggestion,omitempty"`
}

type ReadError struct {
	Stage   string      `json:"stage"`
	Outcome string      `json:"outcome"`
	Issues  []ReadIssue `json:"issues"`
	IDs     []uuid.UUID `json:"ids,omitempty"`
	Cause   error       `json:"-"`
}

func (e *ReadError) Error() string {
	return fmt.Sprintf("read %s: %v", e.Stage, e.Cause)
}

func (e *ReadError) Unwrap() error { return e.Cause }

type AggregatedMemoryItem struct {
	Memory memory.MemoryResponse `json:"memory"`
	Detail any                   `json:"detail"`
	Links  *[]link.LinkResponse  `json:"links,omitempty"`
}

type ScoreBreakdown struct {
	Lifecycle float64 `json:"lifecycle"`
	Vector    float64 `json:"vector"`
	Text      float64 `json:"text"`
}

type ScoredMemoryItem struct {
	Memory         memory.MemoryResponse `json:"memory"`
	Detail         any                   `json:"detail"`
	Score          float64               `json:"score"`
	ScoreBreakdown ScoreBreakdown        `json:"score_breakdown"`
	Hop            *int                  `json:"hop,omitempty"`
}

func ParseReadID(objectType, raw string) (uuid.UUID, error) {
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

func decodeUUIDSlice(objectType, fieldPath string, raw json.RawMessage) ([]uuid.UUID, error) {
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

func decodeOptionalEmbedding(objectType, path string, raw json.RawMessage) (*pgvector.Vector, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	if err := memory.ValidateEmbedding(trimmed); err != nil {
		return nil, InvalidArgError(objectType, nil, path, err.Error(), "提供有限数值组成的非空浮点数组", gorm.ErrInvalidData)
	}
	var vals []float32
	if err := json.Unmarshal(trimmed, &vals); err != nil || len(vals) == 0 {
		return nil, InvalidArgError(objectType, nil, path, path+" 必须是非空有限数值数组", "提供有限数值组成的非空浮点数组", gorm.ErrInvalidData)
	}
	vec := pgvector.NewVector(vals)
	return &vec, nil
}

func decodeOptionalQuery(objectType string, raw *string) (string, error) {
	if raw == nil {
		return "", nil
	}
	if strings.ContainsRune(*raw, 0) {
		return "", InvalidArgError(objectType, nil, "query", "query 不能包含 NUL 字符", "移除 NUL 字符", gorm.ErrInvalidData)
	}
	return strings.TrimSpace(*raw), nil
}

func resolveWeights(objectType string, vecW, textW *float64) (float64, float64, error) {
	vw, tw := 0.7, 0.3
	if vecW != nil {
		if math.IsNaN(*vecW) || math.IsInf(*vecW, 0) || *vecW < 0 {
			return 0, 0, InvalidArgError(objectType, nil, "vec_weight", "vec_weight 必须是有限非负数值", "传入 >= 0 的有限数值", gorm.ErrInvalidData)
		}
		vw = *vecW
	}
	if textW != nil {
		if math.IsNaN(*textW) || math.IsInf(*textW, 0) || *textW < 0 {
			return 0, 0, InvalidArgError(objectType, nil, "text_weight", "text_weight 必须是有限非负数值", "传入 >= 0 的有限数值", gorm.ErrInvalidData)
		}
		tw = *textW
	}
	if vw+tw <= 0 {
		return 0, 0, InvalidArgError(objectType, nil, "vec_weight", "vec_weight 与 text_weight 不能同时为 0", "至少使一个权重大于 0", gorm.ErrInvalidData)
	}
	return vw, tw, nil
}

func MissingArgError(objectType, path, reason string, cause error) error {
	det := &ReadError{
		Stage: "decode", Outcome: "not_applied", Cause: cause,
		Issues: []ReadIssue{{ObjectType: objectType, Path: path, Reason: reason, Suggestion: "按接口契约提供必填参数"}},
	}
	return apperr.WithDetails(apperr.New(apperr.CodeMissingArgument, "缺少必要参数", cause), det)
}

func DecodeBodyError(objectType, path, reason string, cause error) error {
	det := &ReadError{
		Stage: "decode", Outcome: "not_applied", Cause: cause,
		Issues: []ReadIssue{{ObjectType: objectType, Path: path, Reason: reason, Suggestion: "检查 JSON 格式与字段名"}},
	}
	return apperr.WithDetails(apperr.New(apperr.CodeInvalidRequestBody, "请求体格式错误", cause), det)
}

func InvalidArgError(objectType string, index *int, path, reason, suggestion string, cause error) error {
	det := &ReadError{
		Stage: "validate", Outcome: "not_applied", Cause: cause,
		Issues: []ReadIssue{{ObjectType: objectType, Index: index, Path: path, Reason: reason, Suggestion: suggestion}},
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
