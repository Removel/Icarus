package utils

import (
	"testing"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
)

func TestIndexCreateIssues(t *testing.T) {
	issues := []dto.CreateIssue{
		{ObjectType: "entity", Path: "name", Reason: "缺少名称"},
		{ObjectType: "entity", Path: "attr_key", Reason: "实体不能混入属性"},
	}
	indexed := IndexCreateIssues(issues, 1)
	if len(indexed) != 2 || indexed[0].Index == nil || *indexed[0].Index != 1 || indexed[0].Path != "items[1].name" || indexed[1].Path != "items[1].attr_key" || indexed[1].ObjectType != "entity" || indexed[0].Reason != "缺少名称" {
		t.Fatalf("批量错误必须保留内容并标记输入位置: %+v", indexed)
	}
	if issues[0].Index != nil || issues[0].Path != "name" {
		t.Fatalf("不能改写原始校验结果: %+v", issues)
	}
}

func TestResolveRecordDecayDays(t *testing.T) {
	if v := ResolveRecordDecayDays("event", "short"); v == nil || *v != 14 {
		t.Fatalf("event decay = %v, want 14", v)
	}
	if v := ResolveRecordDecayDays("knowledge", "long"); v == nil || *v != 90 {
		t.Fatalf("knowledge decay = %v, want 90", v)
	}
	if v := ResolveRecordDecayDays("rule", "long"); v != nil {
		t.Fatalf("rule decay = %v, want nil", v)
	}
	if v := ResolveRecordDecayDays("entity", "mid"); v != nil {
		t.Fatalf("entity decay = %v, want nil", v)
	}
}
