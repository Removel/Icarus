package service

import (
	"testing"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
)

func TestIndexCreateIssues(t *testing.T) {
	issues := []dto.CreateIssue{
		{ObjectType: "entity", Path: "name", Reason: "缺少名称"},
		{ObjectType: "entity", Path: "attr_key", Reason: "实体不能混入属性"},
	}
	indexed := indexCreateIssues(issues, 1)
	if len(indexed) != 2 || indexed[0].Index == nil || *indexed[0].Index != 1 || indexed[0].Path != "items[1].name" || indexed[1].Path != "items[1].attr_key" || indexed[1].ObjectType != "entity" || indexed[0].Reason != "缺少名称" {
		t.Fatalf("批量错误必须保留内容并标记输入位置: %+v", indexed)
	}
	if issues[0].Index != nil || issues[0].Path != "name" {
		t.Fatalf("不能改写原始校验结果: %+v", issues)
	}
}
