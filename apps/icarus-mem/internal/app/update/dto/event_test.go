package dto

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
)

func TestEventUpdateRejectsExternalEmbedding(t *testing.T) {
	id := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	for _, value := range []string{`null`, `[1,2]`} {
		if _, err := DecodeEventUpdate(id, strings.NewReader(`{"embedding":`+value+`}`)); err == nil {
			t.Fatal("不应接受外部向量")
		}
	}
}

func TestEventUpdateDecode(t *testing.T) {
	id1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")

	plan, err := DecodeEventUpdate(id1, strings.NewReader(`{"status":"active","tier":"mid","importance":0,"decay_days":null,"content":"新事件","time_text":null,"time_range":null}`))
	if err != nil {
		t.Fatalf("合法 event 更新解码失败: %v", err)
	}
	if plan.MemoryFields["status"] != "active" || plan.MemoryFields["tier"] != "mid" ||
		plan.MemoryFields["decay_days"] != nil || plan.MemoryFields["embedding"] != nil ||
		plan.DetailFields["content"] != "新事件" || plan.DetailFields["time_text"] != nil || plan.DetailFields["time_range"] != nil {
		t.Fatalf("字段映射异常: %+v", plan)
	}

	// 非法 time_range -> 100001
	_, err = DecodeEventUpdate(id1, strings.NewReader(`{"time_range":"not-a-range"}`))
	code, _, details, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
	det, ok := details.(*UpdateError)
	if code != apperr.CodeInvalidArgument || !ok || det.Issues[0].Path != "time_range" {
		t.Fatalf("非法 time_range 期望 100001, got code=%d det=%#v", code, det)
	}

	// 批量重复 ID 精确定位 items[1].id -> 100001
	_, err = DecodeEventBatchUpdate(strings.NewReader(`{"items":[{"id":"` + id1.String() + `","content":"a"},{"id":"` + id1.String() + `","content":"b"}]}`))
	code, _, details, _ = apperr.Resolve(err, apperr.CodeMemoryNotFound)
	det, ok = details.(*UpdateError)
	if code != apperr.CodeInvalidArgument || !ok || det.Issues[0].Path != "items[1].id" {
		t.Fatalf("批内重复 ID 期望定位 items[1].id: code=%d det=%#v", code, det)
	}
}
