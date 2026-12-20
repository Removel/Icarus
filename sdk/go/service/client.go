package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const (
	Normal = "normal"
	Urgent = "urgent"
)

// Event is an observation. The backend derives its source from the service key.
type Event struct {
	Sender     string            `json:"sender"`
	Content    string            `json:"content"`
	Priority   string            `json:"priority,omitempty"`
	Metadata   map[string]string `json:"metadata,omitempty"`
	UserID     string            `json:"user_id,omitempty"`
	OccurredAt string            `json:"occurred_at,omitempty"` // RFC 3339, defaults to backend receipt time
}

// ReportEvent returns the queue acknowledgement, not an Agent result. It never retries.
func (s *Service) ReportEvent(ctx context.Context, event Event) (string, error) {
	if s.cfg.EventsURL == "" {
		return "", errors.New("missing EventsURL")
	}
	data, err := s.post(ctx, s.cfg.EventsURL+"/events", event)
	if err != nil {
		return "", err
	}
	var result struct {
		ID string `json:"event_id"`
	}
	if json.Unmarshal(data, &result) != nil || strings.TrimSpace(result.ID) == "" {
		return "", errors.New("missing event acknowledgement")
	}
	return result.ID, nil
}

func (s *Service) post(ctx context.Context, endpoint string, payload any) (json.RawMessage, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.cfg.ServiceKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("backend HTTP status %d", resp.StatusCode)
	}
	// Only small acknowledgements are expected. Never surface an upstream body or message.
	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	var result struct {
		Code *int            `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if len(data) > limit || json.Unmarshal(data, &result) != nil || result.Code == nil {
		return nil, errors.New("invalid backend acknowledgement")
	}
	if *result.Code != 0 {
		return nil, fmt.Errorf("backend error code %d", *result.Code)
	}
	return result.Data, nil
}
