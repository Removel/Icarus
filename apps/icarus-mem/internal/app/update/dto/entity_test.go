package dto

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
)

func TestEntityUpdateDecodeAndNodeTypeIsolation(t *testing.T) {
	id1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")

	// 禁止修改 node_type -> 100003
	_, err := DecodeEntityUpdate(id1, strings.NewReader(`{"node_type":"attribute"}`))
	code, _, _, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
	if code != apperr.CodeInvalidRequestBody {
		t.Fatalf("传 node_type 期望 100003, got %d (%v)", code, err)
	}

	// entity 节点允许 entity_type/name，拒绝 attr_key/attr_value
	p1, err := DecodeEntityUpdate(id1, strings.NewReader(`{"name":"李四","entity_type":"person"}`))
	if err != nil {
		t.Fatalf("解码 entity 更新失败: %v", err)
	}
	if err := p1.ValidateAgainstNodeType("entity", nil); err != nil {
		t.Fatalf("entity 校验失败: %v", err)
	}
	if err := p1.ValidateAgainstNodeType("attribute", nil); err == nil {
		t.Fatal("attribute 节点传 name/entity_type 必须报错")
	}

	// attribute 节点允许 attr_value: null，拒绝 name
	p2, err := DecodeEntityUpdate(id1, strings.NewReader(`{"attr_key":"role","attr_value":null}`))
	if err != nil {
		t.Fatalf("解码 attribute 更新失败: %v", err)
	}
	if err := p2.ValidateAgainstNodeType("attribute", nil); err != nil {
		t.Fatalf("attribute 允许 attr_value: null, got %v", err)
	}
	if err := p2.ValidateAgainstNodeType("entity", nil); err == nil {
		t.Fatal("entity 节点传 attr_key/attr_value 必须报错")
	}

	// 仅改 memory 元数据对两种 node_type 均合法
	p3, err := DecodeEntityUpdate(id1, strings.NewReader(`{"tier":"long"}`))
	if err != nil || p3.ValidateAgainstNodeType("entity", nil) != nil || p3.ValidateAgainstNodeType("attribute", nil) != nil {
		t.Fatalf("仅改 memory 元数据应合法: err=%v", err)
	}
}
