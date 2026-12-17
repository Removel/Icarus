package delivery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

var agentClient = &http.Client{
	Timeout:       10 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Send 单次投递，只有 Agent 明确确认同一事件已入队才返回成功。
func Send(ctx context.Context, baseURL, eventID string, data []byte) error {
	endpoint := strings.TrimRight(baseURL, "/") + "/events"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := agentClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Agent 返回 HTTP %d", resp.StatusCode)
	}
	const maxAckSize = 64 << 10
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAckSize+1))
	if err != nil {
		return err
	}
	var ack struct {
		EventID  string `json:"event_id"`
		Accepted bool   `json:"accepted"`
	}
	if len(body) > maxAckSize || json.Unmarshal(body, &ack) != nil || ack.EventID != eventID || !ack.Accepted {
		return errors.New("Agent 未确认接收当前事件")
	}
	return nil
}
