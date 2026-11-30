package entity

import (
	"encoding/json"
	"errors"
	"testing"

	"gorm.io/datatypes"
	"gorm.io/gorm"
)

func TestEntityUpdateRequestFields(t *testing.T) {
	var patch EntityUpdateRequest
	if err := json.Unmarshal([]byte(`{"attr_value":null}`), &patch); err != nil {
		t.Fatal(err)
	}
	fields, err := patch.Fields()
	if err != nil || string(fields["attr_value"].(datatypes.JSON)) != "null" || len(fields) != 1 {
		t.Fatalf("JSON null 丢失: %v %v", fields, err)
	}
	if _, err := (EntityUpdateRequest{}).Fields(); !errors.Is(err, gorm.ErrInvalidData) {
		t.Fatal("必须拒绝空更新")
	}
}
