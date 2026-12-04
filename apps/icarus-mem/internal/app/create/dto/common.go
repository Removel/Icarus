// Package dto 定义完整记忆创建的传输对象，不增加持久化模型。
package dto

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

const MaxRecordRefRunes = 64

// CreateIssue 使用调用方的字段路径和零基索引定位创建问题，不暴露 SQL 或内部连接信息。
type CreateIssue struct {
	ObjectType string `json:"object_type"`
	Index      *int   `json:"index,omitempty"`
	Path       string `json:"path"`
	Reason     string `json:"reason"`
	Suggestion string `json:"suggestion,omitempty"`
}

// CreateError 只将安全详情序列化；Cause 保留错误链供日志与业务码映射使用。
// 提交或回滚结果不确定时，IDs 用于调用方核对，不代表这些对象已创建成功。
type CreateError struct {
	Stage   string        `json:"stage"`
	Outcome string        `json:"outcome"`
	Issues  []CreateIssue `json:"issues"`
	IDs     []uuid.UUID   `json:"ids,omitempty"`
	Cause   error         `json:"-"`
}

func (e *CreateError) Error() string {
	return fmt.Sprintf("create %s: %v", e.Stage, e.Cause)
}
func (e *CreateError) Unwrap() error { return e.Cause }

// 保留事件已使用的公开名称，其他对象直接复用统一创建错误。
type EventCreateIssue = CreateIssue
type EventCreateError = CreateError

// validateCreateMetadata 复用已有 memory 请求类型，集中校验各创建对象共用的元数据。
func validateCreateMetadata(r memory.MemoryCreateRequest) []CreateIssue {
	issues := make([]CreateIssue, 0)
	add := func(path, reason, suggestion string) {
		issues = append(issues, CreateIssue{ObjectType: r.Kind, Path: path, Reason: reason, Suggestion: suggestion})
	}
	if r.Importance == nil || !(*r.Importance >= 0 && *r.Importance <= 1) {
		add("importance", "必须显式提供 0 到 1 的有限数值", "根据记忆价值明确给出评分；0 是合法值")
	}
	if r.SourceTrust == nil || !(*r.SourceTrust >= 0 && *r.SourceTrust <= 1) {
		add("source_trust", "必须显式提供 0 到 1 的有限数值", "根据用户直述、外部观测或模型推断明确给出可信度")
	}
	if strings.TrimSpace(r.Source) == "" {
		add("source", "必须提供非空白的来源类别", "填写实际来源，不要求固定枚举")
	}
	if len(r.DecayDays) == 0 {
		add("decay_days", "缺少衰减配置，漏传不等于不衰减", "显式提供有限正数，或 null 表示不衰减")
	} else if err := memory.ValidateDecayDays(r.DecayDays); err != nil {
		add("decay_days", err.Error(), "显式提供有限正数，或 null 表示不衰减")
	}
	if err := memory.ValidateEmbedding(r.Embedding); err != nil {
		add("embedding", err.Error(), "提供有限数值组成的非空数组，或省略／传 null")
	}
	for _, field := range []struct {
		path  string
		value *string
	}{
		{"source", &r.Source}, {"source_ref", r.SourceRef},
	} {
		if field.value != nil && strings.ContainsRune(*field.value, 0) {
			add(field.path, "文本不能包含 NUL 字符", "移除不可存储的 NUL 字符")
		}
	}
	return issues
}

func attributeContainsNUL(value any) bool {
	switch v := value.(type) {
	case string:
		return strings.ContainsRune(v, 0)
	case []any:
		for _, item := range v {
			if attributeContainsNUL(item) {
				return true
			}
		}
	case map[string]any:
		for key, item := range v {
			if strings.ContainsRune(key, 0) || attributeContainsNUL(item) {
				return true
			}
		}
	}
	return false
}

// RecordEndpointRef 表示显式联系的端点，ref 与 memory_id 必须且只能二选一。
type RecordEndpointRef struct {
	Ref      *string `json:"ref"`
	MemoryID *string `json:"memory_id"`

	refPresent      bool
	memoryIDPresent bool
}

func (e *RecordEndpointRef) UnmarshalJSON(data []byte) error {
	var raw struct {
		Ref      json.RawMessage `json:"ref"`
		MemoryID json.RawMessage `json:"memory_id"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return err
	}
	type alias struct {
		Ref      *string `json:"ref"`
		MemoryID *string `json:"memory_id"`
	}
	var parsed alias
	if err := json.Unmarshal(data, &parsed); err != nil {
		return err
	}
	e.Ref = parsed.Ref
	e.MemoryID = parsed.MemoryID
	e.refPresent = len(raw.Ref) > 0
	e.memoryIDPresent = len(raw.MemoryID) > 0
	return nil
}

// RecordLinkRequest 是组合写入入口共用的显式联系入参。
type RecordLinkRequest struct {
	From        RecordEndpointRef `json:"from"`
	To          RecordEndpointRef `json:"to"`
	Category    string            `json:"category"`
	Description string            `json:"description"`
	Source      string            `json:"source"`
}

type RecordLinkResultResponse struct {
	Index int       `json:"index"`
	ID    uuid.UUID `json:"id"`
}

type RecordMembershipResponse struct {
	Ref string    `json:"ref"`
	ID  uuid.UUID `json:"id"`
}

type RecordEndpointTarget struct {
	Ref      string
	MemoryID uuid.UUID
	IsLocal  bool
}

type RecordLinkPlan struct {
	Index       int
	From        RecordEndpointTarget
	To          RecordEndpointTarget
	Category    string
	Description string
	Source      string
}

type RecordNodeMeta struct {
	Kind     string
	NodeType string
}

// DecodeStrictJSONObject 严格解码单个 JSON 对象，拒绝未知字段和尾随内容。
func DecodeStrictJSONObject(data []byte, dst any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	var extra any
	if trailing := decoder.Decode(&extra); !errors.Is(trailing, io.EOF) {
		return errors.New("请求体必须只包含一个 JSON 对象")
	}
	return nil
}

// DecodeJSONErrorField 从标准库 JSON 解码错误中提取字段路径。
func DecodeJSONErrorField(err error) string {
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

// DecodeStrictRawSlice 区分字段省略、显式 JSON null 与非数组值，保留各元素原始 JSON。
func DecodeStrictRawSlice(raw json.RawMessage, objectType, fieldPath string) (elems []json.RawMessage, isExplicitNull bool, issue *CreateIssue) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, false, nil
	}
	if bytes.Equal(trimmed, []byte("null")) {
		return nil, true, &CreateIssue{
			ObjectType: objectType,
			Path:       fieldPath,
			Reason:     "数组字段不能显式传 null",
			Suggestion: "省略该字段或传入空数组 []",
		}
	}
	var items []json.RawMessage
	if err := json.Unmarshal(trimmed, &items); err != nil {
		return nil, false, &CreateIssue{
			ObjectType: objectType,
			Path:       fieldPath,
			Reason:     "字段必须是 JSON 数组",
			Suggestion: "传入数组元素列表，或省略该字段",
		}
	}
	return items, false, nil
}

// DecodeStrictRecordLink 分两级严格解码联系及嵌套端点对象，保留 from/to 前缀以便定位未知字段。
func DecodeStrictRecordLink(elem []byte) (RecordLinkRequest, string, error) {
	var raw struct {
		From        json.RawMessage `json:"from"`
		To          json.RawMessage `json:"to"`
		Category    string          `json:"category"`
		Description string          `json:"description"`
		Source      string          `json:"source"`
	}
	if err := DecodeStrictJSONObject(elem, &raw); err != nil {
		return RecordLinkRequest{}, DecodeJSONErrorField(err), err
	}
	decodeEndpoint := func(epRaw json.RawMessage, epName string) (RecordEndpointRef, string, error) {
		trimmed := bytes.TrimSpace(epRaw)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			return RecordEndpointRef{}, "", nil
		}
		var ep RecordEndpointRef
		if err := DecodeStrictJSONObject(trimmed, &ep); err != nil {
			sub := DecodeJSONErrorField(err)
			if sub != "" {
				return RecordEndpointRef{}, epName + "." + sub, err
			}
			return RecordEndpointRef{}, epName, err
		}
		return ep, "", nil
	}
	fromEP, subPath, err := decodeEndpoint(raw.From, "from")
	if err != nil {
		return RecordLinkRequest{}, subPath, err
	}
	toEP, subPath, err := decodeEndpoint(raw.To, "to")
	if err != nil {
		return RecordLinkRequest{}, subPath, err
	}
	return RecordLinkRequest{
		From:        fromEP,
		To:          toEP,
		Category:    raw.Category,
		Description: raw.Description,
		Source:      raw.Source,
	}, "", nil
}

// ValidateRecordTopContext 校验顶层 channel_id 与 source_ref，不依赖数据库状态。
func ValidateRecordTopContext(channelIDStr, sourceRef, objectType string) (uuid.UUID, string, []CreateIssue) {
	issues := make([]CreateIssue, 0)
	var chID uuid.UUID
	trimmedCh := strings.TrimSpace(channelIDStr)
	if trimmedCh == "" || strings.ContainsRune(channelIDStr, 0) {
		issues = append(issues, CreateIssue{
			ObjectType: objectType,
			Path:       "channel_id",
			Reason:     "必须提供非空白的 channel_id",
			Suggestion: "由调用侧传入当前活跃 channel.id",
		})
	} else {
		parsed, err := uuid.Parse(trimmedCh)
		if err != nil || parsed == uuid.Nil {
			issues = append(issues, CreateIssue{
				ObjectType: objectType,
				Path:       "channel_id",
				Reason:     "channel_id 必须是有效的非零 UUID",
				Suggestion: "提供已创建且活跃的 channel.id",
			})
		} else {
			chID = parsed
		}
	}

	trimmedRef := strings.TrimSpace(sourceRef)
	if trimmedRef == "" {
		issues = append(issues, CreateIssue{
			ObjectType: objectType,
			Path:       "source_ref",
			Reason:     "必须提供非空白的来源对话标识",
			Suggestion: "由调用侧注入当前对话标识",
		})
	} else if strings.ContainsRune(sourceRef, 0) {
		issues = append(issues, CreateIssue{
			ObjectType: objectType,
			Path:       "source_ref",
			Reason:     "文本不能包含 NUL 字符",
			Suggestion: "移除不可存储的 NUL 字符",
		})
	}
	return chID, trimmedRef, issues
}

// ValidateRecordRef 校验单条新记忆临时标签并检查跨分组唯一性。
func ValidateRecordRef(ref, objectType, path string, index *int, seen map[string]int) ([]CreateIssue, bool) {
	if strings.TrimSpace(ref) == "" {
		return []CreateIssue{{
			ObjectType: objectType,
			Index:      index,
			Path:       path,
			Reason:     "必须提供非空白的临时 ref 标签",
			Suggestion: "使用可读短标签标记本次新建条目",
		}}, false
	}
	if strings.ContainsRune(ref, 0) {
		return []CreateIssue{{
			ObjectType: objectType,
			Index:      index,
			Path:       path,
			Reason:     "文本不能包含 NUL 字符",
			Suggestion: "移除不可存储的 NUL 字符",
		}}, false
	}
	trimmed := strings.TrimSpace(ref)
	if utf8.RuneCountInString(trimmed) > MaxRecordRefRunes {
		return []CreateIssue{{
			ObjectType: objectType,
			Index:      index,
			Path:       path,
			Reason:     fmt.Sprintf("临时 ref 长度不能超过 %d 个字符", MaxRecordRefRunes),
			Suggestion: "使用更简短的临时标签",
		}}, false
	}
	if seen != nil {
		if _, exists := seen[trimmed]; exists {
			return []CreateIssue{{
				ObjectType: objectType,
				Index:      index,
				Path:       path,
				Reason:     "临时 ref 在本次请求内重复",
				Suggestion: "保证所有新记忆的 ref 跨分组唯一",
			}}, false
		}
		if index != nil {
			seen[trimmed] = *index
		} else {
			seen[trimmed] = 0
		}
	}
	return nil, true
}

// ValidateRecordLinks 执行联系静态字段、本地 ref 解析、自环、静态 attribute 及批内重边检查。
func ValidateRecordLinks(
	links []RecordLinkRequest,
	pathPrefix string,
	localRefs map[string]RecordNodeMeta,
	requireAtLeastOneLocal bool,
	forbidAttribute bool,
) ([]RecordLinkPlan, *CreateError) {
	issues := make([]CreateIssue, 0)
	plans := make([]RecordLinkPlan, len(links))

	for i, item := range links {
		idx := i
		itemPath := fmt.Sprintf("%s[%d]", pathPrefix, i)
		add := func(subPath, reason, suggestion string) {
			fullPath := itemPath
			if subPath != "" {
				fullPath += "." + subPath
			}
			issues = append(issues, CreateIssue{
				ObjectType: "link",
				Index:      &idx,
				Path:       fullPath,
				Reason:     reason,
				Suggestion: suggestion,
			})
		}

		fromTarget, fromOK := parseEndpointRef(item.From, "from", localRefs, add)
		toTarget, toOK := parseEndpointRef(item.To, "to", localRefs, add)

		switch item.Category {
		case "related", "identity", "attribute", "evolution", "membership":
			if forbidAttribute && item.Category == "attribute" {
				add("category", "知识上传入口不支持创建 attribute 关系", "使用 related、identity、evolution 或 membership")
			}
		default:
			add("category", "关系类别不合法", "使用 related、identity、attribute、evolution 或 membership")
		}

		if strings.TrimSpace(item.Description) == "" {
			add("description", "必须提供非空白关系说明", "填写该关系的语义说明")
		} else if strings.ContainsRune(item.Description, 0) {
			add("description", "文本不能包含 NUL 字符", "移除不可存储的 NUL 字符")
		}
		if strings.TrimSpace(item.Source) == "" {
			add("source", "必须提供非空白来源类别", "填写实际来源类别")
		} else if strings.ContainsRune(item.Source, 0) {
			add("source", "文本不能包含 NUL 字符", "移除不可存储的 NUL 字符")
		}

		if fromOK && toOK {
			if (fromTarget.IsLocal && toTarget.IsLocal && fromTarget.Ref == toTarget.Ref) ||
				(!fromTarget.IsLocal && !toTarget.IsLocal && fromTarget.MemoryID == toTarget.MemoryID) {
				add("to", "禁止建立指向自身的自环关系", "选择不同的目标节点建立关系")
			}
			if requireAtLeastOneLocal && !fromTarget.IsLocal && !toTarget.IsLocal {
				add("", "知识上传入口的联系至少有一端必须是本次上传的知识", "至少将 from 或 to 指向本次知识的 ref")
			}
			if item.Category == "attribute" && !forbidAttribute {
				if fromTarget.IsLocal {
					meta := localRefs[fromTarget.Ref]
					if meta.Kind != "entity" || meta.NodeType != "entity" {
						add("from", "attribute 关系的起点必须是 node_type=entity 的实体", "将实体本体设为 from，属性设为 to")
					}
				}
				if toTarget.IsLocal {
					meta := localRefs[toTarget.Ref]
					if meta.Kind != "entity" || meta.NodeType != "attribute" {
						add("to", "attribute 关系的终点必须是 node_type=attribute 的属性", "将实体本体设为 from，属性设为 to")
					}
				}
			}
		}

		plans[i] = RecordLinkPlan{
			Index:       i,
			From:        fromTarget,
			To:          toTarget,
			Category:    item.Category,
			Description: strings.TrimSpace(item.Description),
			Source:      strings.TrimSpace(item.Source),
		}
	}

	if len(issues) > 0 {
		return nil, &CreateError{
			Stage:   "validate",
			Outcome: "not_applied",
			Issues:  issues,
			Cause:   gorm.ErrInvalidData,
		}
	}

	type batchLinkKey struct {
		FromLocal bool
		FromRef   string
		FromID    uuid.UUID
		ToLocal   bool
		ToRef     string
		ToID      uuid.UUID
		Category  string
	}
	seen := make(map[batchLinkKey]int, len(plans))
	dupIssues := make([]CreateIssue, 0)
	for i, p := range plans {
		k := batchLinkKey{
			FromLocal: p.From.IsLocal, FromRef: p.From.Ref, FromID: p.From.MemoryID,
			ToLocal: p.To.IsLocal, ToRef: p.To.Ref, ToID: p.To.MemoryID,
			Category: p.Category,
		}
		if firstIdx, exists := seen[k]; exists {
			idx := i
			dupIssues = append(dupIssues, CreateIssue{
				ObjectType: "link",
				Index:      &idx,
				Path:       fmt.Sprintf("%s[%d]", pathPrefix, i),
				Reason:     fmt.Sprintf("与 %s[%d] 构成重复关系", pathPrefix, firstIdx),
				Suggestion: "同一批次内不允许重复建立相同方向与类别的关系",
			})
			continue
		}
		seen[k] = i
	}
	if len(dupIssues) > 0 {
		return nil, &CreateError{
			Stage:   "validate",
			Outcome: "not_applied",
			Issues:  dupIssues,
			Cause:   gorm.ErrDuplicatedKey,
		}
	}
	return plans, nil
}

func parseEndpointRef(
	ep RecordEndpointRef,
	field string,
	localRefs map[string]RecordNodeMeta,
	add func(subPath, reason, suggestion string),
) (RecordEndpointTarget, bool) {
	hasRef := ep.Ref != nil || ep.refPresent
	hasID := ep.MemoryID != nil || ep.memoryIDPresent
	if hasRef == hasID {
		add(field, "端点必须且只能提供 ref 或 memory_id 之一", "使用 {\"ref\": \"...\"} 或 {\"memory_id\": \"...\"}")
		return RecordEndpointTarget{}, false
	}
	if hasRef {
		if ep.Ref == nil {
			add(field+".ref", "引用的临时标签不能为空白、null 或包含 NUL", "提供本次请求中已声明的非空白 ref")
			return RecordEndpointTarget{}, false
		}
		raw := *ep.Ref
		if strings.TrimSpace(raw) == "" || strings.ContainsRune(raw, 0) {
			add(field+".ref", "引用的临时标签不能为空白或包含 NUL", "提供本次请求中已声明的非空白 ref")
			return RecordEndpointTarget{}, false
		}
		trimmed := strings.TrimSpace(raw)
		if _, ok := localRefs[trimmed]; !ok {
			add(field+".ref", "引用的临时标签不存在", "使用本次请求中已声明的 ref，或改用已有 memory_id")
			return RecordEndpointTarget{}, false
		}
		return RecordEndpointTarget{Ref: trimmed, IsLocal: true}, true
	}
	if ep.MemoryID == nil {
		add(field+".memory_id", "memory_id 必须是有效的非零 UUID", "提供已有活跃 memory.id")
		return RecordEndpointTarget{}, false
	}
	rawID := *ep.MemoryID
	if strings.TrimSpace(rawID) == "" || strings.ContainsRune(rawID, 0) {
		add(field+".memory_id", "memory_id 不能为空白或包含 NUL", "提供有效的非零 UUID")
		return RecordEndpointTarget{}, false
	}
	parsed, err := uuid.Parse(strings.TrimSpace(rawID))
	if err != nil || parsed == uuid.Nil {
		add(field+".memory_id", "memory_id 必须是有效的非零 UUID", "提供已有活跃 memory.id")
		return RecordEndpointTarget{}, false
	}
	return RecordEndpointTarget{MemoryID: parsed, IsLocal: false}, true
}
