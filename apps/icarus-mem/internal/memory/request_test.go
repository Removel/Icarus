package memory

import (
	"encoding/json"
	"testing"
)

func TestMemoryUpdateRequestFields(t *testing.T) {
	var request MemoryUpdateRequest
	if err := json.Unmarshal([]byte(`{"importance":0,"decay_days":null}`), &request); err != nil {
		t.Fatal(err)
	}
	fields, err := request.Fields()
	if err != nil {
		t.Fatal(err)
	}
	if len(fields) != 2 || fields["importance"] != float32(0) {
		t.Fatalf("零值或未提供的字段处理不正确: %v", fields)
	}
	if value, ok := fields["decay_days"]; !ok || value != nil {
		t.Fatal("显式 null 必须转成数据库 NULL 更新")
	}
}
