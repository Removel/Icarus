package dto

import (
	"encoding/json"
	"io"

	"github.com/google/uuid"
)

type BatchGetRequest struct {
	IDs             []uuid.UUID
	IncludeArchived bool
	IncludeLinks    bool
}

type BatchGetResponse struct {
	Items []AggregatedMemoryItem `json:"items"`
}

type KnowledgeContentResponse struct {
	MemoryID         uuid.UUID `json:"memory_id"`
	Title            string    `json:"title"`
	DocumentRevision string    `json:"document_revision"`
	ContentHash      string    `json:"content_hash"`
	Content          string    `json:"content"`
	SizeBytes        int64     `json:"size_bytes"`
}

func DecodeBatchGetRequest(reader io.Reader) (BatchGetRequest, error) {
	var raw struct {
		IDs             json.RawMessage `json:"ids"`
		IncludeArchived bool            `json:"include_archived"`
		IncludeLinks    bool            `json:"include_links"`
	}
	if err := DecodeSingleObject("memory", reader, &raw); err != nil {
		return BatchGetRequest{}, err
	}
	ids, err := decodeUUIDSlice("memory", "ids", raw.IDs)
	if err != nil {
		return BatchGetRequest{}, err
	}
	return BatchGetRequest{
		IDs:             ids,
		IncludeArchived: raw.IncludeArchived,
		IncludeLinks:    raw.IncludeLinks,
	}, nil
}
