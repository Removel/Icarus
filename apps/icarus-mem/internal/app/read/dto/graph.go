package dto

import (
	"encoding/json"
	"io"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

type EvolutionSearchRequest struct {
	MemoryID        uuid.UUID
	Direction       string
	MaxDepth        int
	IncludeArchived bool
}

type EvolutionNodeItem struct {
	Memory memory.MemoryResponse `json:"memory"`
	Detail any                   `json:"detail"`
	Depth  int                   `json:"depth"`
}

type EvolutionEdgeItem struct {
	ID          uuid.UUID `json:"id"`
	FromRef     uuid.UUID `json:"from_ref"`
	ToRef       uuid.UUID `json:"to_ref"`
	Description string    `json:"description"`
}

type EvolutionSearchResponse struct {
	RootID    uuid.UUID           `json:"root_id"`
	Truncated bool                `json:"truncated"`
	Nodes     []EvolutionNodeItem `json:"nodes"`
	Edges     []EvolutionEdgeItem `json:"edges"`
}

type LinkSearchRequest struct {
	AnchorKind string
	AnchorID   uuid.UUID
	Categories []string
	Direction  string
	Depth      int
	Limit      int
}

type LinkNeighborItem struct {
	Kind    string                   `json:"kind"`
	Memory  *memory.MemoryResponse   `json:"memory,omitempty"`
	Detail  any                      `json:"detail,omitempty"`
	Channel *channel.ChannelResponse `json:"channel,omitempty"`
	Depth   int                      `json:"depth"`
}

type LinkSearchResponse struct {
	AnchorKind string             `json:"anchor_kind"`
	AnchorID   uuid.UUID          `json:"anchor_id"`
	Truncated  bool               `json:"truncated"`
	Neighbors  []LinkNeighborItem `json:"neighbors"`
	Edges      []link.LinkResponse `json:"edges"`
}

func DecodeEvolutionSearchRequest(reader io.Reader) (EvolutionSearchRequest, error) {
	var raw struct {
		MemoryID        string `json:"memory_id"`
		Direction       string `json:"direction"`
		MaxDepth        *int   `json:"max_depth"`
		IncludeArchived bool   `json:"include_archived"`
	}
	if err := DecodeSingleObject("memory", reader, &raw); err != nil {
		return EvolutionSearchRequest{}, err
	}
	if strings.TrimSpace(raw.MemoryID) == "" || strings.ContainsRune(raw.MemoryID, 0) {
		return EvolutionSearchRequest{}, MissingArgError("memory", "memory_id", "缺少必填字段 memory_id", gorm.ErrInvalidData)
	}
	memID, err := uuid.Parse(strings.TrimSpace(raw.MemoryID))
	if err != nil || memID == uuid.Nil {
		return EvolutionSearchRequest{}, InvalidArgError("memory", nil, "memory_id", "memory_id 必须是有效的非零 UUID", "", gorm.ErrInvalidData)
	}
	dir := raw.Direction
	if dir == "" {
		dir = "both"
	}
	if dir != "both" && dir != "backward" && dir != "forward" {
		return EvolutionSearchRequest{}, InvalidArgError("memory", nil, "direction", "direction 仅支持 both、backward 或 forward", "", gorm.ErrInvalidData)
	}
	maxDepth := 5
	if raw.MaxDepth != nil {
		if *raw.MaxDepth < 1 || *raw.MaxDepth > 10 {
			return EvolutionSearchRequest{}, InvalidArgError("memory", nil, "max_depth", "max_depth 必须在 1 到 10 之间", "", gorm.ErrInvalidData)
		}
		maxDepth = *raw.MaxDepth
	}
	return EvolutionSearchRequest{
		MemoryID:        memID,
		Direction:       dir,
		MaxDepth:        maxDepth,
		IncludeArchived: raw.IncludeArchived,
	}, nil
}

func DecodeLinkSearchRequest(reader io.Reader) (LinkSearchRequest, error) {
	var raw struct {
		AnchorKind string          `json:"anchor_kind"`
		AnchorID   string          `json:"anchor_id"`
		Categories json.RawMessage `json:"categories"`
		Direction  string          `json:"direction"`
		Depth      *int            `json:"depth"`
		Limit      *int            `json:"limit"`
	}
	if err := DecodeSingleObject("link", reader, &raw); err != nil {
		return LinkSearchRequest{}, err
	}
	anchorKind := raw.AnchorKind
	if anchorKind == "" {
		anchorKind = "memory"
	}
	if anchorKind != "memory" && anchorKind != "channel" {
		return LinkSearchRequest{}, InvalidArgError("link", nil, "anchor_kind", "anchor_kind 仅支持 memory 或 channel", "", gorm.ErrInvalidData)
	}
	if strings.TrimSpace(raw.AnchorID) == "" || strings.ContainsRune(raw.AnchorID, 0) {
		return LinkSearchRequest{}, MissingArgError("link", "anchor_id", "缺少必填字段 anchor_id", gorm.ErrInvalidData)
	}
	anchorID, err := uuid.Parse(strings.TrimSpace(raw.AnchorID))
	if err != nil || anchorID == uuid.Nil {
		return LinkSearchRequest{}, InvalidArgError("link", nil, "anchor_id", "anchor_id 必须是有效的非零 UUID", "", gorm.ErrInvalidData)
	}
	cats, err := decodeEnumSlice("link", "categories", raw.Categories, map[string]bool{
		"related": true, "identity": true, "attribute": true, "evolution": true, "membership": true,
	})
	if err != nil {
		return LinkSearchRequest{}, err
	}
	dir := raw.Direction
	if dir == "" {
		dir = "both"
	}
	if dir != "both" && dir != "out" && dir != "in" {
		return LinkSearchRequest{}, InvalidArgError("link", nil, "direction", "direction 仅支持 both、out 或 in", "", gorm.ErrInvalidData)
	}
	depth := 1
	if raw.Depth != nil {
		if *raw.Depth < 1 || *raw.Depth > 3 {
			return LinkSearchRequest{}, InvalidArgError("link", nil, "depth", "depth 必须在 1 到 3 之间", "", gorm.ErrInvalidData)
		}
		depth = *raw.Depth
	}
	limit := 50
	if raw.Limit != nil {
		if *raw.Limit < 1 || *raw.Limit > 100 {
			return LinkSearchRequest{}, InvalidArgError("link", nil, "limit", "limit 必须在 1 到 100 之间", "", gorm.ErrInvalidData)
		}
		limit = *raw.Limit
	}
	return LinkSearchRequest{
		AnchorKind: anchorKind,
		AnchorID:   anchorID,
		Categories: cats,
		Direction:  dir,
		Depth:      depth,
		Limit:      limit,
	}, nil
}
