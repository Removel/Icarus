package dto

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/entity"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/rule"
)

type RecordEventRequest struct {
	Ref         string          `json:"ref"`
	Content     string          `json:"content"`
	TimeText    *string         `json:"time_text"`
	TimeRange   *string         `json:"time_range"`
	Importance  *float32        `json:"importance"`
	SourceTrust *float32        `json:"source_trust"`
	Source      string          `json:"source"`
	Embedding   json.RawMessage `json:"embedding"`
}

type RecordRuleRequest struct {
	Ref         string          `json:"ref"`
	Content     string          `json:"content"`
	Condition   *string         `json:"condition"`
	Importance  *float32        `json:"importance"`
	SourceTrust *float32        `json:"source_trust"`
	Source      string          `json:"source"`
	Embedding   json.RawMessage `json:"embedding"`
}

type RecordEntityRequest struct {
	Ref         string          `json:"ref"`
	NodeType    string          `json:"node_type"`
	EntityType  *string         `json:"entity_type"`
	Name        *string         `json:"name"`
	AttrKey     *string         `json:"attr_key"`
	AttrValue   json.RawMessage `json:"attr_value"`
	Tier        string          `json:"tier"`
	Importance  *float32        `json:"importance"`
	SourceTrust *float32        `json:"source_trust"`
	Source      string          `json:"source"`
	Embedding   json.RawMessage `json:"embedding"`

	entityTypePresent bool
	namePresent       bool
	attrKeyPresent    bool
}

func (e *RecordEntityRequest) UnmarshalJSON(data []byte) error {
	var raw struct {
		Ref         string          `json:"ref"`
		NodeType    string          `json:"node_type"`
		EntityType  json.RawMessage `json:"entity_type"`
		Name        json.RawMessage `json:"name"`
		AttrKey     json.RawMessage `json:"attr_key"`
		AttrValue   json.RawMessage `json:"attr_value"`
		Tier        string          `json:"tier"`
		Importance  *float32        `json:"importance"`
		SourceTrust *float32        `json:"source_trust"`
		Source      string          `json:"source"`
		Embedding   json.RawMessage `json:"embedding"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return err
	}
	type alias struct {
		Ref         string          `json:"ref"`
		NodeType    string          `json:"node_type"`
		EntityType  *string         `json:"entity_type"`
		Name        *string         `json:"name"`
		AttrKey     *string         `json:"attr_key"`
		AttrValue   json.RawMessage `json:"attr_value"`
		Tier        string          `json:"tier"`
		Importance  *float32        `json:"importance"`
		SourceTrust *float32        `json:"source_trust"`
		Source      string          `json:"source"`
		Embedding   json.RawMessage `json:"embedding"`
	}
	var parsed alias
	if err := json.Unmarshal(data, &parsed); err != nil {
		return err
	}
	e.Ref = parsed.Ref
	e.NodeType = parsed.NodeType
	e.EntityType = parsed.EntityType
	e.Name = parsed.Name
	e.AttrKey = parsed.AttrKey
	e.AttrValue = parsed.AttrValue
	e.Tier = parsed.Tier
	e.Importance = parsed.Importance
	e.SourceTrust = parsed.SourceTrust
	e.Source = parsed.Source
	e.Embedding = parsed.Embedding
	e.entityTypePresent = len(raw.EntityType) > 0
	e.namePresent = len(raw.Name) > 0
	e.attrKeyPresent = len(raw.AttrKey) > 0
	return nil
}

type RecordCreateRequest struct {
	ChannelID string          `json:"channel_id"`
	SourceRef string          `json:"source_ref"`
	Events    json.RawMessage `json:"events"`
	Rules     json.RawMessage `json:"rules"`
	Entities  json.RawMessage `json:"entities"`
	Links     json.RawMessage `json:"links"`

	decoded       bool
	decodedEvents []RecordEventRequest
	decodedRules  []RecordRuleRequest
	decodedEnts   []RecordEntityRequest
	decodedLinks  []RecordLinkRequest
}

type RecordMemoryRefResponse struct {
	Ref      string    `json:"ref"`
	MemoryID uuid.UUID `json:"memory_id"`
}

type RecordCreateResponse struct {
	Events      []RecordMemoryRefResponse  `json:"events"`
	Rules       []RecordMemoryRefResponse  `json:"rules"`
	Entities    []RecordMemoryRefResponse  `json:"entities"`
	Links       []RecordLinkResultResponse `json:"links"`
	Memberships []RecordMembershipResponse `json:"memberships"`
}

type RecordPreparedEvent struct {
	Ref    string
	Memory memory.Memory
	Detail event.Event
}

type RecordPreparedRule struct {
	Ref    string
	Memory memory.Memory
	Detail rule.Rule
}

type RecordPreparedEntity struct {
	Ref    string
	Memory memory.Memory
	Detail entity.Entity
}

type RecordPreparedBatch struct {
	ChannelID uuid.UUID
	SourceRef string
	Events    []RecordPreparedEvent
	Rules     []RecordPreparedRule
	Entities  []RecordPreparedEntity
	Links     []RecordLinkPlan
}

// DecodeRecordCreateRequest 严格解码普通记录入参，并按组内下标定位未知字段或类型错误。
func DecodeRecordCreateRequest(reader io.Reader) (*RecordCreateRequest, error) {
	if reader == nil {
		return nil, recordDecodeError(io.EOF, "record", nil, "")
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, recordDecodeError(err, "record", nil, "")
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, recordDecodeError(io.EOF, "record", nil, "")
	}

	var req RecordCreateRequest
	if err := DecodeStrictJSONObject(data, &req); err != nil {
		return nil, recordDecodeError(err, "record", nil, DecodeJSONErrorField(err))
	}
	if err := req.decodeGroups(); err != nil {
		return nil, err
	}
	return &req, nil
}

func (r *RecordCreateRequest) decodeGroups() error {
	decodeSlice := func(raw json.RawMessage, group, objType string, decodeElem func(int, json.RawMessage) error) error {
		elems, isNull, issue := DecodeStrictRawSlice(raw, "record", group)
		if isNull {
			return nil
		}
		if issue != nil {
			return &apperr.Error{
				Code: apperr.CodeInvalidRequestBody, Message: "创建请求格式错误", Cause: gorm.ErrInvalidData,
				Details: &CreateError{Stage: "decode", Outcome: "not_applied", Issues: []CreateIssue{*issue}, Cause: gorm.ErrInvalidData},
			}
		}
		for i, elem := range elems {
			if err := decodeElem(i, elem); err != nil {
				return err
			}
		}
		return nil
	}

	r.decodedEvents = nil
	r.decodedRules = nil
	r.decodedEnts = nil
	r.decodedLinks = nil

	if err := decodeSlice(r.Events, "events", "event", func(i int, elem json.RawMessage) error {
		var item RecordEventRequest
		if err := DecodeStrictJSONObject(elem, &item); err != nil {
			idx := i
			return recordDecodeError(err, "event", &idx, joinGroupFieldPath("events", i, DecodeJSONErrorField(err)))
		}
		r.decodedEvents = append(r.decodedEvents, item)
		return nil
	}); err != nil {
		return err
	}

	if err := decodeSlice(r.Rules, "rules", "rule", func(i int, elem json.RawMessage) error {
		var item RecordRuleRequest
		if err := DecodeStrictJSONObject(elem, &item); err != nil {
			idx := i
			return recordDecodeError(err, "rule", &idx, joinGroupFieldPath("rules", i, DecodeJSONErrorField(err)))
		}
		r.decodedRules = append(r.decodedRules, item)
		return nil
	}); err != nil {
		return err
	}

	if err := decodeSlice(r.Entities, "entities", "entity", func(i int, elem json.RawMessage) error {
		var item RecordEntityRequest
		if err := DecodeStrictJSONObject(elem, &item); err != nil {
			idx := i
			return recordDecodeError(err, "entity", &idx, joinGroupFieldPath("entities", i, DecodeJSONErrorField(err)))
		}
		r.decodedEnts = append(r.decodedEnts, item)
		return nil
	}); err != nil {
		return err
	}

	if err := decodeSlice(r.Links, "links", "link", func(i int, elem json.RawMessage) error {
		item, subPath, err := DecodeStrictRecordLink(elem)
		if err != nil {
			idx := i
			return recordDecodeError(err, "link", &idx, joinGroupFieldPath("links", i, subPath))
		}
		r.decodedLinks = append(r.decodedLinks, item)
		return nil
	}); err != nil {
		return err
	}

	r.decoded = true
	return nil
}

// Prepare 执行全量静态校验、ref 跨组索引、策略字段填充与联系批内查重。
func (r RecordCreateRequest) Prepare(resolveDecay func(kind, tier string) *float32) (*RecordPreparedBatch, error) {
	issues := make([]CreateIssue, 0)

	checkGroupNull := func(raw json.RawMessage, group string) bool {
		_, isNull, issue := DecodeStrictRawSlice(raw, "record", group)
		if isNull && issue != nil {
			issues = append(issues, *issue)
			return true
		}
		if issue != nil {
			issues = append(issues, *issue)
			return true
		}
		return false
	}

	hasNullOrInvalidGroup := false
	for _, g := range []struct {
		raw  json.RawMessage
		name string
	}{
		{r.Events, "events"}, {r.Rules, "rules"}, {r.Entities, "entities"}, {r.Links, "links"},
	} {
		if checkGroupNull(g.raw, g.name) {
			hasNullOrInvalidGroup = true
		}
	}

	if !r.decoded && !hasNullOrInvalidGroup {
		if err := r.decodeGroups(); err != nil {
			return nil, err
		}
	}

	channelID, sourceRef, topIssues := ValidateRecordTopContext(r.ChannelID, r.SourceRef, "record")
	issues = append(issues, topIssues...)

	if !hasNullOrInvalidGroup {
		totalMem := len(r.decodedEvents) + len(r.decodedRules) + len(r.decodedEnts)
		if totalMem == 0 && len(r.decodedLinks) == 0 {
			issues = append(issues, CreateIssue{
				ObjectType: "record",
				Path:       "",
				Reason:     "至少需要创建 1 条记忆或 1 条显式联系",
				Suggestion: "提供至少一条 events、rules、entities 或 links",
			})
		}
		if totalMem > 100 {
			issues = append(issues, CreateIssue{
				ObjectType: "record",
				Path:       "",
				Reason:     "单次请求最多创建 100 条记忆",
				Suggestion: "拆分为多次请求，确保 events + rules + entities 不超过 100 条",
			})
		}
		if len(r.decodedLinks) > 100 {
			issues = append(issues, CreateIssue{
				ObjectType: "record",
				Path:       "links",
				Reason:     "单次请求最多提交 100 条显式联系",
				Suggestion: "调整 links 数量至 100 条以内",
			})
		}
	}

	seenRefs := make(map[string]int)
	localMeta := make(map[string]RecordNodeMeta)
	prepared := &RecordPreparedBatch{
		ChannelID: channelID,
		SourceRef: sourceRef,
		Events:    make([]RecordPreparedEvent, 0, len(r.decodedEvents)),
		Rules:     make([]RecordPreparedRule, 0, len(r.decodedRules)),
		Entities:  make([]RecordPreparedEntity, 0, len(r.decodedEnts)),
	}

	for i, item := range r.decodedEvents {
		idx := i
		itemIssues := make([]CreateIssue, 0)
		refIssues, refOK := ValidateRecordRef(item.Ref, "event", fmt.Sprintf("events[%d].ref", i), &idx, seenRefs)
		itemIssues = append(itemIssues, refIssues...)

		if strings.TrimSpace(item.Content) == "" {
			itemIssues = append(itemIssues, CreateIssue{ObjectType: "event", Index: &idx, Path: fmt.Sprintf("events[%d].content", i), Reason: "必须提供非空白的完整事件描述", Suggestion: "填写完整事件描述"})
		}
		srcRefCopy := sourceRef
		metaReq := memory.MemoryCreateRequest{
			Kind: "event", Tier: "short", Importance: item.Importance, SourceTrust: item.SourceTrust,
			Source: strings.TrimSpace(item.Source), SourceRef: &srcRefCopy,
			DecayDays: json.RawMessage("null"), Embedding: item.Embedding,
		}
		for _, metaIssue := range validateCreateMetadata(metaReq) {
			metaIssue.Index = &idx
			metaIssue.Path = fmt.Sprintf("events[%d].%s", i, metaIssue.Path)
			itemIssues = append(itemIssues, metaIssue)
		}
		if err := event.ValidateTimeRange(item.TimeRange); err != nil {
			itemIssues = append(itemIssues, CreateIssue{ObjectType: "event", Index: &idx, Path: fmt.Sprintf("events[%d].time_range", i), Reason: err.Error(), Suggestion: "提供有效的绝对时间范围；无法可靠估计时使用 null"})
		}
		for _, f := range []struct {
			name string
			val  *string
		}{
			{"content", &item.Content}, {"time_text", item.TimeText},
		} {
			if f.val != nil && strings.ContainsRune(*f.val, 0) {
				itemIssues = append(itemIssues, CreateIssue{ObjectType: "event", Index: &idx, Path: fmt.Sprintf("events[%d].%s", i, f.name), Reason: "文本不能包含 NUL 字符", Suggestion: "移除不可存储的 NUL 字符"})
			}
		}
		issues = append(issues, itemIssues...)
		if refOK {
			localMeta[strings.TrimSpace(item.Ref)] = RecordNodeMeta{Kind: "event"}
		}
		if len(itemIssues) == 0 {
			mem, err := metaReq.Model()
			if err != nil {
				issues = append(issues, CreateIssue{ObjectType: "event", Index: &idx, Path: fmt.Sprintf("events[%d]", i), Reason: "元数据转换失败"})
				continue
			}
			mem.Status = "active"
			mem.DecayDays = applyDecayPolicy(resolveDecay, "event", "short")
			prepared.Events = append(prepared.Events, RecordPreparedEvent{
				Ref:    strings.TrimSpace(item.Ref),
				Memory: *mem,
				Detail: event.Event{Content: item.Content, TimeText: item.TimeText, TimeRange: item.TimeRange},
			})
		}
	}

	for i, item := range r.decodedRules {
		idx := i
		itemIssues := make([]CreateIssue, 0)
		refIssues, refOK := ValidateRecordRef(item.Ref, "rule", fmt.Sprintf("rules[%d].ref", i), &idx, seenRefs)
		itemIssues = append(itemIssues, refIssues...)

		if strings.TrimSpace(item.Content) == "" {
			itemIssues = append(itemIssues, CreateIssue{ObjectType: "rule", Index: &idx, Path: fmt.Sprintf("rules[%d].content", i), Reason: "必须提供非空白的完整行为要求", Suggestion: "填写完整规则，适用条件单独放在 condition"})
		}
		srcRefCopy := sourceRef
		metaReq := memory.MemoryCreateRequest{
			Kind: "rule", Tier: "long", Importance: item.Importance, SourceTrust: item.SourceTrust,
			Source: strings.TrimSpace(item.Source), SourceRef: &srcRefCopy,
			DecayDays: json.RawMessage("null"), Embedding: item.Embedding,
		}
		for _, metaIssue := range validateCreateMetadata(metaReq) {
			metaIssue.Index = &idx
			metaIssue.Path = fmt.Sprintf("rules[%d].%s", i, metaIssue.Path)
			itemIssues = append(itemIssues, metaIssue)
		}
		for _, f := range []struct {
			name string
			val  *string
		}{
			{"content", &item.Content}, {"condition", item.Condition},
		} {
			if f.val != nil && strings.ContainsRune(*f.val, 0) {
				itemIssues = append(itemIssues, CreateIssue{ObjectType: "rule", Index: &idx, Path: fmt.Sprintf("rules[%d].%s", i, f.name), Reason: "文本不能包含 NUL 字符", Suggestion: "移除不可存储的 NUL 字符"})
			}
		}
		issues = append(issues, itemIssues...)
		if refOK {
			localMeta[strings.TrimSpace(item.Ref)] = RecordNodeMeta{Kind: "rule"}
		}
		if len(itemIssues) == 0 {
			mem, err := metaReq.Model()
			if err != nil {
				issues = append(issues, CreateIssue{ObjectType: "rule", Index: &idx, Path: fmt.Sprintf("rules[%d]", i), Reason: "元数据转换失败"})
				continue
			}
			mem.Status = "active"
			mem.DecayDays = applyDecayPolicy(resolveDecay, "rule", "long")
			cond := item.Condition
			if cond != nil && strings.TrimSpace(*cond) == "" {
				cond = nil
			}
			prepared.Rules = append(prepared.Rules, RecordPreparedRule{
				Ref:    strings.TrimSpace(item.Ref),
				Memory: *mem,
				Detail: rule.Rule{Content: item.Content, Condition: cond},
			})
		}
	}

	for i, item := range r.decodedEnts {
		idx := i
		itemIssues := make([]CreateIssue, 0)
		refIssues, refOK := ValidateRecordRef(item.Ref, "entity", fmt.Sprintf("entities[%d].ref", i), &idx, seenRefs)
		itemIssues = append(itemIssues, refIssues...)

		addEnt := func(subPath, reason, suggestion string) {
			itemIssues = append(itemIssues, CreateIssue{
				ObjectType: "entity", Index: &idx, Path: fmt.Sprintf("entities[%d].%s", i, subPath), Reason: reason, Suggestion: suggestion,
			})
		}
		nonblank := func(v *string) bool { return v != nil && strings.TrimSpace(*v) != "" }
		switch item.NodeType {
		case "entity":
			if !nonblank(item.EntityType) {
				addEnt("entity_type", "实体本体必须提供非空白的实体分类", "填写人物、圈层、账号、物品等分类，不要求固定枚举")
			}
			if !nonblank(item.Name) {
				addEnt("name", "实体本体必须提供非空白名称", "填写实体的名称或展示名")
			}
			if item.AttrKey != nil || item.attrKeyPresent {
				addEnt("attr_key", "实体本体不能混入属性键", "属性应单独创建为 node_type=attribute 的记录")
			}
			if len(item.AttrValue) > 0 {
				addEnt("attr_value", "实体本体不能混入属性值；JSON null 也不是 SQL NULL", "省略 attr_value，属性值放在独立的 attribute 记录中")
			}
		case "attribute":
			if item.EntityType != nil || item.entityTypePresent {
				addEnt("entity_type", "属性记录不能使用实体分类字段", "省略 entity_type，用 attr_key 描述属性名称")
			}
			if item.Name != nil || item.namePresent {
				addEnt("name", "属性记录不能使用实体名称字段", "省略 name，用 attr_key 和 attr_value 描述属性")
			}
			if !nonblank(item.AttrKey) {
				addEnt("attr_key", "属性记录必须提供非空白属性键", "填写这项可独立变化事实的标识")
			}
			if len(item.AttrValue) == 0 {
				addEnt("attr_value", "属性记录必须显式提供属性值，漏传不等于 JSON null", "提供有效 JSON；0、false、空字符串、容器和 null 都可作为值")
			} else if !json.Valid(item.AttrValue) {
				addEnt("attr_value", "属性值必须是有效 JSON", "提供 JSON 字符串、数值、布尔值、数组、对象或 null")
			} else {
				dec := json.NewDecoder(bytes.NewReader(item.AttrValue))
				dec.UseNumber()
				var val any
				if err := dec.Decode(&val); err != nil || attributeContainsNUL(val) {
					addEnt("attr_value", "属性 JSON 的字符串或键不能包含 NUL 字符", "移除 JSON 字符串和对象键中的 NUL 字符")
				}
			}
		default:
			addEnt("node_type", "必须明确区分实体本体或属性记录", "提供 entity 或 attribute")
		}
		if item.Tier != "short" && item.Tier != "mid" && item.Tier != "long" {
			addEnt("tier", "必须显式提供记忆层级", "根据实体或属性的用途提供 short、mid 或 long")
		}
		srcRefCopy := sourceRef
		metaReq := memory.MemoryCreateRequest{
			Kind: "entity", Tier: item.Tier, Importance: item.Importance, SourceTrust: item.SourceTrust,
			Source: strings.TrimSpace(item.Source), SourceRef: &srcRefCopy,
			DecayDays: json.RawMessage("null"), Embedding: item.Embedding,
		}
		for _, metaIssue := range validateCreateMetadata(metaReq) {
			metaIssue.Index = &idx
			metaIssue.Path = fmt.Sprintf("entities[%d].%s", i, metaIssue.Path)
			itemIssues = append(itemIssues, metaIssue)
		}
		for _, f := range []struct {
			name string
			val  *string
		}{
			{"entity_type", item.EntityType}, {"name", item.Name}, {"attr_key", item.AttrKey},
		} {
			if f.val != nil && strings.ContainsRune(*f.val, 0) {
				addEnt(f.name, "文本不能包含 NUL 字符", "移除不可存储的 NUL 字符")
			}
		}
		issues = append(issues, itemIssues...)
		if refOK {
			localMeta[strings.TrimSpace(item.Ref)] = RecordNodeMeta{Kind: "entity", NodeType: item.NodeType}
		}
		if len(itemIssues) == 0 {
			mem, err := metaReq.Model()
			if err != nil {
				issues = append(issues, CreateIssue{ObjectType: "entity", Index: &idx, Path: fmt.Sprintf("entities[%d]", i), Reason: "元数据转换失败"})
				continue
			}
			mem.Status = "active"
			mem.DecayDays = applyDecayPolicy(resolveDecay, "entity", item.Tier)
			prepared.Entities = append(prepared.Entities, RecordPreparedEntity{
				Ref:    strings.TrimSpace(item.Ref),
				Memory: *mem,
				Detail: entity.Entity{
					NodeType: item.NodeType, EntityType: item.EntityType, Name: item.Name,
					AttrKey: item.AttrKey, AttrValue: datatypes.JSON(item.AttrValue),
				},
			})
		}
	}

	var dupLinkErr *CreateError
	if !hasNullOrInvalidGroup {
		plans, linkErr := ValidateRecordLinks(r.decodedLinks, "links", localMeta, false, false)
		if linkErr != nil {
			if errors.Is(linkErr.Cause, gorm.ErrDuplicatedKey) {
				dupLinkErr = linkErr
			} else {
				issues = append(issues, linkErr.Issues...)
			}
		} else {
			prepared.Links = plans
		}
	}

	if len(issues) > 0 {
		return nil, &CreateError{
			Stage: "validate", Outcome: "not_applied", Issues: issues, Cause: gorm.ErrInvalidData,
		}
	}
	if dupLinkErr != nil {
		return nil, apperr.WithDetails(
			apperr.New(apperr.CodeResourceConflict, "关系已存在", gorm.ErrDuplicatedKey),
			dupLinkErr,
		)
	}
	return prepared, nil
}

func applyDecayPolicy(resolveDecay func(kind, tier string) *float32, kind, tier string) *float32 {
	if resolveDecay == nil {
		return nil
	}
	v := resolveDecay(kind, tier)
	if v == nil {
		return nil
	}
	if math.IsNaN(float64(*v)) || math.IsInf(float64(*v), 0) || *v <= 0 {
		return nil
	}
	copyVal := *v
	return &copyVal
}

func joinGroupFieldPath(group string, index int, sub string) string {
	base := fmt.Sprintf("%s[%d]", group, index)
	if sub == "" {
		return base
	}
	return base + "." + sub
}

func recordDecodeError(err error, objectType string, index *int, path string) error {
	code, reason := apperr.CodeInvalidRequestBody, err.Error()
	if errors.Is(err, io.EOF) {
		code, reason = apperr.CodeMissingArgument, "缺少 JSON 请求体"
	}
	return &apperr.Error{
		Code: code, Message: "创建请求格式错误", Cause: err,
		Details: &CreateError{
			Stage: "decode", Outcome: "not_applied", Cause: err,
			Issues: []CreateIssue{{
				ObjectType: objectType, Index: index, Path: path, Reason: reason,
				Suggestion: "按接口字段提供有效 JSON，不要传入服务端生成字段或 AI 侧未转换字段",
			}},
		},
	}
}
