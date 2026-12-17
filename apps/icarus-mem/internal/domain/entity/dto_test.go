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

func TestEntityResponseJSON(t *testing.T) {
	raw, err := json.Marshal(NewEntityResponse(Entity{AttrValue: datatypes.JSON("false")}))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil || fields["attr_value"] != false || fields["name"] != nil {
		t.Fatalf("响应必须保留 JSON 值和 SQL NULL: %s, %v", raw, err)
	}
}
