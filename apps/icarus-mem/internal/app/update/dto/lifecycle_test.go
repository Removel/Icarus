package dto

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
)

func TestUsageAndMaintainDecode(t *testing.T) {
	id1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	id2 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000012")

	// UsageFeedbackRequest
	for _, body := range []string{"", `{}`} {
		_, err := DecodeUsageFeedback(strings.NewReader(body))
		code, _, _, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
		if code != apperr.CodeMissingArgument {
			t.Fatalf("usage %q 期望 100002, got %d", body, code)
		}
	}
	_, err := DecodeUsageFeedback(strings.NewReader(`{"memory_ids":["` + id1.String() + `","` + id1.String() + `"]}`))
	code, _, details, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
	det, ok := details.(*UpdateError)
	if code != apperr.CodeInvalidArgument || !ok || det.Issues[0].Path != "memory_ids[1]" {
		t.Fatalf("usage 重复 ID 期望定位 memory_ids[1]: code=%d det=%#v", code, det)
	}
	ids, err := DecodeUsageFeedback(strings.NewReader(`{"memory_ids":["` + id1.String() + `","` + id2.String() + `"]}`))
	if err != nil || len(ids) != 2 || ids[0] != id1 || ids[1] != id2 {
		t.Fatalf("合法 usage 解析失败: ids=%v err=%v", ids, err)
	}

	// MaintainRequest：默认 limit=100, dry_run=false
	req, err := DecodeMaintainRequest(strings.NewReader(`{}`))
	if err != nil || len(req.IDs) != 0 || req.Limit != 100 || req.DryRun {
		t.Fatalf("空对象默认 maintain 参数异常: req=%+v err=%v", req, err)
	}
	reqEmpty, err := DecodeMaintainRequest(nil)
	if err != nil || reqEmpty.Limit != 100 || reqEmpty.DryRun {
		t.Fatalf("nil body 默认 maintain 参数异常: req=%+v err=%v", reqEmpty, err)
	}

	// ids 与 limit 互斥 -> 100001
	_, err = DecodeMaintainRequest(strings.NewReader(`{"ids":["` + id1.String() + `"],"limit":10}`))
	code, _, _, _ = apperr.Resolve(err, apperr.CodeMemoryNotFound)
	if code != apperr.CodeInvalidArgument {
		t.Fatalf("ids 与 limit 互斥期望 100001, got %d", code)
	}
	_, err = DecodeMaintainRequest(strings.NewReader(`{"limit":0}`))
	code, _, _, _ = apperr.Resolve(err, apperr.CodeMemoryNotFound)
	if code != apperr.CodeInvalidArgument {
		t.Fatalf("limit=0 期望 100001, got %d", code)
	}
}
