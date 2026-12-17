package rule

import (
	"encoding/json"
	"errors"
	"testing"

	"gorm.io/gorm"
)

func TestRuleUpdateRequestFields(t *testing.T) {
	var patch RuleUpdateRequest
	if err := json.Unmarshal([]byte(`{"condition":null}`), &patch); err != nil {
		t.Fatal(err)
	}
	fields, err := patch.Fields()
	if err != nil || fields["condition"] != nil || len(fields) != 1 {
		t.Fatalf("NULL 或未传字段丢失: %v %v", fields, err)
	}
	if _, err := (RuleUpdateRequest{}).Fields(); !errors.Is(err, gorm.ErrInvalidData) {
		t.Fatal("必须拒绝空更新")
	}
}
