package dto

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
)

func TestLinkUpdateDecode(t *testing.T) {
	id1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000041")

	// 禁止修改端点与类别 -> 100003
	for _, body := range []string{
		`{"from_kind":"memory"}`,
		`{"from_ref":"` + id1.String() + `"}`,
		`{"to_kind":"channel"}`,
		`{"to_ref":"` + id1.String() + `"}`,
		`{"category":"related"}`,
	} {
		_, err := DecodeLinkUpdate(id1, strings.NewReader(body))
		code, _, _, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
		if code != apperr.CodeInvalidRequestBody {
			t.Fatalf("%s 期望 100003, got %d (%v)", body, code, err)
		}
	}

	// PATCH status=deleted -> 100001
	_, err := DecodeLinkUpdate(id1, strings.NewReader(`{"status":"deleted"}`))
	code, _, _, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
	if code != apperr.CodeInvalidArgument {
		t.Fatalf("status=deleted 期望 100001, got %d", code)
	}

	plan, err := DecodeLinkUpdate(id1, strings.NewReader(`{"description":"补充关系","status":"active","source":"manual","source_ref":null}`))
	if err != nil || plan.Fields["description"] != "补充关系" || plan.Fields["source_ref"] != nil || plan.Status == nil || *plan.Status != "active" {
		t.Fatalf("合法 link 更新解码异常: plan=%+v err=%v", plan, err)
	}
}
