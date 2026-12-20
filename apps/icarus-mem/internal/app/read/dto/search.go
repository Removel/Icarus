package dto

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/google/uuid"
	"github.com/pgvector/pgvector-go"
	"gorm.io/gorm"
)

type ShallowRecallRequest struct {
	ChannelID      uuid.UUID
	Mode           string
	Query          string
	QueryEmbedding *pgvector.Vector
	TopK           int
	ExpandHops     int
	VecWeight      float64
	TextWeight     float64
}

type ShallowRecallResponse struct {
	ChannelID uuid.UUID          `json:"channel_id"`
	Mode      string             `json:"mode"`
	Items     []ScoredMemoryItem `json:"items"`
}

// ChannelPage is an unranked, stable page rather than a top-k similarity search.
type ChannelPage struct {
	Kind   string `form:"kind" binding:"omitempty,oneof=entity event rule knowledge"`
	Status string `form:"status" binding:"omitempty,oneof=active archived"`
	Tier   string `form:"tier" binding:"omitempty,oneof=short mid long"`
	Page   int    `form:"page,default=1" binding:"min=1"`
	Limit  int    `form:"limit,default=20" binding:"min=1,max=100"`
}

type ChannelMemoryPage struct {
	Items []AggregatedMemoryItem `json:"items"`
	Total int64                  `json:"total"`
}

type SearchRequest struct {
	Mode            string
	Query           string
	QueryEmbedding  *pgvector.Vector
	Kinds           []string
	EntityView      string
	ChannelID       *uuid.UUID
	Tiers           []string
	Tags            []string
	IncludeArchived bool
	TopK            int
	VecWeight       float64
	TextWeight      float64
}

type SearchResponse struct {
	TotalCandidates int                `json:"total_candidates"`
	Items           []ScoredMemoryItem `json:"items"`
}

func DecodeShallowRecallRequest(reader io.Reader) (ShallowRecallRequest, error) {
	var raw struct {
		ChannelID      string          `json:"channel_id"`
		Mode           string          `json:"mode"`
		Query          *string         `json:"query"`
		QueryEmbedding json.RawMessage `json:"query_embedding"`
		TopK           *int            `json:"top_k"`
		ExpandHops     *int            `json:"expand_hops"`
		VecWeight      *float64        `json:"vec_weight"`
		TextWeight     *float64        `json:"text_weight"`
	}
	if err := DecodeSingleObject("memory", reader, &raw); err != nil {
		return ShallowRecallRequest{}, err
	}
	if strings.TrimSpace(raw.ChannelID) == "" || strings.ContainsRune(raw.ChannelID, 0) {
		return ShallowRecallRequest{}, MissingArgError("channel", "channel_id", "缺少必填字段 channel_id", gorm.ErrInvalidData)
	}
	chID, err := uuid.Parse(strings.TrimSpace(raw.ChannelID))
	if err != nil || chID == uuid.Nil {
		return ShallowRecallRequest{}, InvalidArgError("channel", nil, "channel_id", "channel_id 必须是有效的非零 UUID", "传入活跃 channel.id", gorm.ErrInvalidData)
	}
	if strings.TrimSpace(raw.Mode) == "" {
		return ShallowRecallRequest{}, MissingArgError("memory", "mode", "缺少必填字段 mode", gorm.ErrInvalidData)
	}
	topK := 20
	expandHops := 0
	switch raw.Mode {
	case "bootstrap":
	case "turn":
		topK = 10
		expandHops = 1
	default:
		return ShallowRecallRequest{}, InvalidArgError("memory", nil, "mode", "mode 仅支持 bootstrap 或 turn", "传入 bootstrap 或 turn", gorm.ErrInvalidData)
	}
	if raw.TopK != nil {
		if *raw.TopK < 1 || *raw.TopK > 50 {
			return ShallowRecallRequest{}, InvalidArgError("memory", nil, "top_k", "top_k 必须在 1 到 50 之间", "", gorm.ErrInvalidData)
		}
		topK = *raw.TopK
	}
	if raw.ExpandHops != nil {
		if *raw.ExpandHops < 0 || *raw.ExpandHops > 1 {
			return ShallowRecallRequest{}, InvalidArgError("memory", nil, "expand_hops", "expand_hops 仅支持 0 或 1", "", gorm.ErrInvalidData)
		}
		expandHops = *raw.ExpandHops
	}
	query, err := decodeOptionalQuery("memory", raw.Query)
	if err != nil {
		return ShallowRecallRequest{}, err
	}
	if len(raw.QueryEmbedding) > 0 {
		return ShallowRecallRequest{}, InvalidArgError("memory", nil, "query_embedding", "查询向量由后端生成，不允许传入", "移除 query_embedding 字段", gorm.ErrInvalidData)
	}
	vw, tw, err := resolveWeights("memory", raw.VecWeight, raw.TextWeight)
	if err != nil {
		return ShallowRecallRequest{}, err
	}
	return ShallowRecallRequest{
		ChannelID:  chID,
		Mode:       raw.Mode,
		Query:      query,
		TopK:       topK,
		ExpandHops: expandHops,
		VecWeight:  vw,
		TextWeight: tw,
	}, nil
}

func DecodeSearchRequest(reader io.Reader) (SearchRequest, error) {
	var raw struct {
		Mode            json.RawMessage `json:"mode"`
		Query           *string         `json:"query"`
		QueryEmbedding  json.RawMessage `json:"query_embedding"`
		Kinds           json.RawMessage `json:"kinds"`
		EntityView      string          `json:"entity_view"`
		ChannelID       *string         `json:"channel_id"`
		Tiers           json.RawMessage `json:"tiers"`
		Tags            json.RawMessage `json:"tags"`
		IncludeArchived bool            `json:"include_archived"`
		TopK            *int            `json:"top_k"`
		VecWeight       *float64        `json:"vec_weight"`
		TextWeight      *float64        `json:"text_weight"`
	}
	if err := DecodeSingleObject("memory", reader, &raw); err != nil {
		return SearchRequest{}, err
	}
	mode := "hybrid"
	if len(raw.Mode) > 0 {
		if err := json.Unmarshal(raw.Mode, &mode); err != nil || bytes.Equal(bytes.TrimSpace(raw.Mode), []byte("null")) {
			return SearchRequest{}, InvalidArgError("memory", nil, "mode", "mode 必须是 keyword、vector 或 hybrid", "省略 mode 使用 hybrid", gorm.ErrInvalidData)
		}
		if mode != "keyword" && mode != "vector" && mode != "hybrid" {
			return SearchRequest{}, InvalidArgError("memory", nil, "mode", "mode 必须是 keyword、vector 或 hybrid", "省略 mode 使用 hybrid", gorm.ErrInvalidData)
		}
	}
	query, err := decodeOptionalQuery("memory", raw.Query)
	if err != nil {
		return SearchRequest{}, err
	}
	if len(raw.QueryEmbedding) > 0 {
		return SearchRequest{}, InvalidArgError("memory", nil, "query_embedding", "查询向量由后端生成，不允许传入", "移除 query_embedding 字段", gorm.ErrInvalidData)
	}
	if query == "" {
		return SearchRequest{}, InvalidArgError("memory", nil, "query", "必须提供非空白 query", "提供检索文本", gorm.ErrInvalidData)
	}

	kinds, err := decodeEnumSlice("memory", "kinds", raw.Kinds, map[string]bool{"event": true, "rule": true, "entity": true, "knowledge": true})
	if err != nil {
		return SearchRequest{}, err
	}
	if v := raw.EntityView; v != "" && ((v != "person" && v != "thing" && v != "attribute") || len(kinds) != 1 || kinds[0] != "entity") {
		return SearchRequest{}, InvalidArgError("memory", nil, "entity_view", "实体子类仅适用于 kinds=[entity]，可选 person、thing 或 attribute", "", gorm.ErrInvalidData)
	}
	tiers, err := decodeEnumSlice("memory", "tiers", raw.Tiers, map[string]bool{"short": true, "mid": true, "long": true})
	if err != nil {
		return SearchRequest{}, err
	}

	var chID *uuid.UUID
	if raw.ChannelID != nil {
		if strings.ContainsRune(*raw.ChannelID, 0) || strings.TrimSpace(*raw.ChannelID) == "" {
			return SearchRequest{}, InvalidArgError("channel", nil, "channel_id", "channel_id 不能为空白或包含 NUL", "", gorm.ErrInvalidData)
		}
		parsed, parseErr := uuid.Parse(strings.TrimSpace(*raw.ChannelID))
		if parseErr != nil || parsed == uuid.Nil {
			return SearchRequest{}, InvalidArgError("channel", nil, "channel_id", "channel_id 必须是有效的非零 UUID", "", gorm.ErrInvalidData)
		}
		chID = &parsed
	}

	tags, err := decodeTagsSlice("knowledge", "tags", raw.Tags)
	if err != nil {
		return SearchRequest{}, err
	}
	if len(tags) > 0 && len(kinds) > 0 {
		hasKnowledge := false
		for _, k := range kinds {
			if k == "knowledge" {
				hasKnowledge = true
				break
			}
		}
		if !hasKnowledge {
			return SearchRequest{}, InvalidArgError("memory", nil, "tags", "传入 tags 过滤时 kinds 必须包含 knowledge 或省略", "在 kinds 中包含 knowledge 或移除 tags", gorm.ErrInvalidData)
		}
	}

	topK := 20
	if raw.TopK != nil {
		if *raw.TopK < 1 || *raw.TopK > 100 {
			return SearchRequest{}, InvalidArgError("memory", nil, "top_k", "top_k 必须在 1 到 100 之间", "", gorm.ErrInvalidData)
		}
		topK = *raw.TopK
	}
	vw, tw, err := resolveWeights("memory", raw.VecWeight, raw.TextWeight)
	if err != nil {
		return SearchRequest{}, err
	}
	return SearchRequest{
		Mode:            mode,
		Query:           query,
		Kinds:           kinds,
		EntityView:      raw.EntityView,
		ChannelID:       chID,
		Tiers:           tiers,
		Tags:            tags,
		IncludeArchived: raw.IncludeArchived,
		TopK:            topK,
		VecWeight:       vw,
		TextWeight:      tw,
	}, nil
}

func decodeEnumSlice(objectType, field string, raw json.RawMessage, allowed map[string]bool) ([]string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, nil
	}
	if bytes.Equal(trimmed, []byte("null")) {
		return nil, InvalidArgError(objectType, nil, field, field+" 不能为 null", "省略该字段或传入非空数组", gorm.ErrInvalidData)
	}
	var vals []string
	if err := json.Unmarshal(trimmed, &vals); err != nil {
		return nil, InvalidArgError(objectType, nil, field, field+" 必须是字符串数组", "", err)
	}
	if len(vals) == 0 {
		return nil, InvalidArgError(objectType, nil, field, field+" 不能为空数组", "省略该字段或传入至少一个元素", gorm.ErrInvalidData)
	}
	seen := make(map[string]int, len(vals))
	for i, v := range vals {
		if !allowed[v] {
			idx := i
			return nil, InvalidArgError(objectType, &idx, fmt.Sprintf("%s[%d]", field, i), fmt.Sprintf("不支持的取值 %q", v), "", gorm.ErrInvalidData)
		}
		if _, dup := seen[v]; dup {
			idx := i
			return nil, InvalidArgError(objectType, &idx, fmt.Sprintf("%s[%d]", field, i), field+" 元素不能重复", "", gorm.ErrInvalidData)
		}
		seen[v] = i
	}
	return vals, nil
}

func decodeTagsSlice(objectType, field string, raw json.RawMessage) ([]string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, nil
	}
	if bytes.Equal(trimmed, []byte("null")) {
		return nil, InvalidArgError(objectType, nil, field, "tags 不能为 null", "省略该字段或传入非空标签数组", gorm.ErrInvalidData)
	}
	var vals []string
	if err := json.Unmarshal(trimmed, &vals); err != nil {
		return nil, InvalidArgError(objectType, nil, field, "tags 必须是字符串数组", "", err)
	}
	clean := make([]string, 0, len(vals))
	seen := make(map[string]bool, len(vals))
	for i, t := range vals {
		if strings.ContainsRune(t, 0) || strings.TrimSpace(t) == "" {
			idx := i
			return nil, InvalidArgError(objectType, &idx, fmt.Sprintf("%s[%d]", field, i), "标签必须是非空白且不含 NUL 的字符串", "", gorm.ErrInvalidData)
		}
		s := strings.TrimSpace(t)
		if !seen[s] {
			seen[s] = true
			clean = append(clean, s)
		}
	}
	return clean, nil
}
