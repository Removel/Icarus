package dto

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
)

func TestRuleUpdateDecode(t *testing.T) {
	id1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	id2 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000012")

	plan, err := DecodeRuleUpdate(id1, strings.NewReader(`{"status":"archived","content":"新规则","condition":null}`))
	if err != nil {
		t.Fatalf("合法 rule 更新解码失败: %v", err)
	}
	if plan.MemoryFields["status"] != "archived" || plan.DetailFields["content"] != "新规则" || plan.DetailFields["condition"] != nil {
		t.Fatalf("rule 字段映射异常: %+v", plan)
	}

	_, err = DecodeRuleUpdate(id1, strings.NewReader(`{"content":"   "}`))
	code, _, _, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
	if code != apperr.CodeInvalidArgument {
		t.Fatalf("空白 content 期望 100001, got %d", code)
	}

	plans, err := DecodeRuleBatchUpdate(strings.NewReader(`{"items":[{"id":"` + id1.String() + `","condition":"白天"},{"id":"` + id2.String() + `","importance":0.9}]}`))
	if err != nil || len(plans) != 2 || plans[0].ID != id1 || plans[1].ID != id2 {
		t.Fatalf("批量 rule 解码失败: plans=%+v err=%v", plans, err)
	}
}
