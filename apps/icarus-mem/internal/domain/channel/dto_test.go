package channel

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
)

func TestChannelUpdateRequestFields(t *testing.T) {
	if _, err := normalizeFields(map[string]any{"id": uuid.New()}); err == nil {
		t.Fatal("主键不能更新")
	}
	if _, err := (ChannelUpdateRequest{Name: json.RawMessage(`null`)}).Fields(); err == nil {
		t.Fatal("非空列不能清为 NULL")
	}
}
