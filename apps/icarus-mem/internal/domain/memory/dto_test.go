package memory

import (
	"encoding/json"
	"testing"
)

func TestMemoryRejectsExternalEmbedding(t *testing.T) {
	for _, value := range []string{`null`, `[1,2]`} {
		var create MemoryCreateRequest
		_ = json.Unmarshal([]byte(`{"source":"manual","decay_days":null,"embedding":`+value+`}`), &create)
		if err := create.Validate(); err == nil {
			t.Fatal("创建不应接受外部向量")
		}
		var update MemoryUpdateRequest
		_ = json.Unmarshal([]byte(`{"embedding":`+value+`}`), &update)
		if _, err := update.Fields(); err == nil {
			t.Fatal("更新不应接受外部向量")
		}
	}
}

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

func TestMemoryResponseJSON(t *testing.T) {
	raw, err := json.Marshal(NewMemoryResponse(Memory{Kind: "event", UseCount: 1}))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if len(fields) != 14 || fields["kind"] != "event" || fields["use_count"] != float64(1) || fields["decay_days"] != nil {
		t.Fatalf("响应字段或可空值发生变化: %s", raw)
	}
	raw, err = json.Marshal(MemoryListResponse{Items: memoryResponses(nil)})
	if err != nil || string(raw) != `{"items":[],"total":0}` {
		t.Fatalf("空列表应保持数组响应: %s, %v", raw, err)
	}
}
