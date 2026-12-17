package dto

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type UsageFeedbackItemResponse struct {
	MemoryID     uuid.UUID `json:"memory_id"`
	UseCount     int32     `json:"use_count"`
	LastUsedAt   time.Time `json:"last_used_at"`
	PreviousTier string    `json:"previous_tier"`
	Tier         string    `json:"tier"`
	Promoted     bool      `json:"promoted"`
	DecayDays    *float32  `json:"decay_days"`
}

type UsageFeedbackResponse struct {
	Items []UsageFeedbackItemResponse `json:"items"`
}

type MaintainRequest struct {
	IDs    []uuid.UUID
	Limit  int
	DryRun bool
}

type MaintainDemoteItem struct {
	MemoryID uuid.UUID `json:"memory_id"`
	FromTier string    `json:"from_tier"`
	ToTier   string    `json:"to_tier"`
	Score    float64   `json:"score"`
}

type MaintainArchiveItem struct {
	MemoryID uuid.UUID `json:"memory_id"`
	FromTier string    `json:"from_tier"`
	Score    float64   `json:"score"`
}

type MaintainResponse struct {
	DryRun    bool                  `json:"dry_run"`
	Evaluated int                   `json:"evaluated"`
	Demoted   []MaintainDemoteItem  `json:"demoted"`
	Archived  []MaintainArchiveItem `json:"archived"`
}

func DecodeUsageFeedback(reader io.Reader) ([]uuid.UUID, error) {
	var body struct {
		MemoryIDs json.RawMessage `json:"memory_ids"`
	}
	if err := DecodeSingleObject("memory", reader, &body); err != nil {
		return nil, err
	}
	return decodeUUIDList("memory", "memory_ids", body.MemoryIDs)
}

func DecodeMaintainRequest(reader io.Reader) (MaintainRequest, error) {
	if reader == nil {
		return MaintainRequest{Limit: 100, DryRun: false}, nil
	}
	rawBytes, err := io.ReadAll(reader)
	if err != nil {
		return MaintainRequest{}, DecodeBodyError("memory", "", "读取请求体失败", err)
	}
	trimmed := bytes.TrimSpace(rawBytes)
	if len(trimmed) == 0 {
		return MaintainRequest{Limit: 100, DryRun: false}, nil
	}
	if trimmed[0] != '{' {
		return MaintainRequest{}, DecodeBodyError("memory", "", "请求体必须是 JSON 对象", errors.New("expected json object"))
	}
	var raw struct {
		IDs    json.RawMessage `json:"ids"`
		Limit  json.RawMessage `json:"limit"`
		DryRun json.RawMessage `json:"dry_run"`
	}
	if err := DecodeStrictJSONObject(trimmed, &raw); err != nil {
		return MaintainRequest{}, DecodeBodyError("memory", decodeJSONErrorField(err), "请求体格式错误或存在未知字段", err)
	}

	hasIDs := len(bytes.TrimSpace(raw.IDs)) > 0
	hasLimit := len(bytes.TrimSpace(raw.Limit)) > 0
	if hasIDs && hasLimit {
		return MaintainRequest{}, InvalidArgError("memory", nil, "ids", "ids 与 limit 不能同时传入", "指定 ids 或指定扫描 limit 二选一", gorm.ErrInvalidData)
	}

	req := MaintainRequest{Limit: 100}
	if hasIDs {
		ids, err := decodeUUIDList("memory", "ids", raw.IDs)
		if err != nil {
			return MaintainRequest{}, err
		}
		req.IDs = ids
		req.Limit = 0
	}
	if hasLimit {
		limitTrim := bytes.TrimSpace(raw.Limit)
		if bytes.Equal(limitTrim, []byte("null")) {
			return MaintainRequest{}, InvalidArgError("memory", nil, "limit", "limit 不能为 null", "传入 1 到 100 的整数", gorm.ErrInvalidData)
		}
		var limit int
		if err := json.Unmarshal(limitTrim, &limit); err != nil || limit < 1 || limit > 100 {
			return MaintainRequest{}, InvalidArgError("memory", nil, "limit", "limit 必须是 1 到 100 的整数", "传入 1 到 100 的整数", gorm.ErrInvalidData)
		}
		req.Limit = limit
	}
	if len(bytes.TrimSpace(raw.DryRun)) > 0 {
		dryTrim := bytes.TrimSpace(raw.DryRun)
		if bytes.Equal(dryTrim, []byte("null")) {
			return MaintainRequest{}, InvalidArgError("memory", nil, "dry_run", "dry_run 不能为 null", "传入 true 或 false", gorm.ErrInvalidData)
		}
		var dry bool
		if err := json.Unmarshal(dryTrim, &dry); err != nil {
			return MaintainRequest{}, InvalidArgError("memory", nil, "dry_run", "dry_run 必须是布尔值", "传入 true 或 false", err)
		}
		req.DryRun = dry
	}
	return req, nil
}
