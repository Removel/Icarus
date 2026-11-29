package event

import (
	"encoding/json"
	"errors"
	"testing"

	"gorm.io/gorm"
)

func TestEventUpdateRequestFields(t *testing.T) {
	var patch EventUpdateRequest
	if err := json.Unmarshal([]byte(`{"time_range":null}`), &patch); err != nil {
		t.Fatal(err)
	}
	fields, err := patch.Fields()
	if err != nil || fields["time_range"] != nil || len(fields) != 1 {
		t.Fatalf("NULL 或未传字段丢失: %v %v", fields, err)
	}
	if _, err := (EventUpdateRequest{}).Fields(); !errors.Is(err, gorm.ErrInvalidData) {
		t.Fatal("必须拒绝空更新")
	}
}
