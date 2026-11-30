package link

import (
	"testing"

	"github.com/google/uuid"
)

func TestLinkServiceCreate(t *testing.T) {
	item := &Link{FromKind: "memory", FromRef: uuid.New(), ToKind: "channel", ToRef: uuid.New(), Category: "membership", Description: "归属", Source: "manual"}
	if err := prepareCreate(item); err != nil || item.ID.Version() != 7 || item.Status != "active" {
		t.Fatalf("关系初始化失败: %+v %v", item, err)
	}
	item.FromRef = uuid.Nil
	if err := prepareCreate(item); err == nil {
		t.Fatal("应拒绝空端点 UUID")
	}
	if _, err := normalizeFields(map[string]any{"created_at": "now"}); err == nil {
		t.Fatal("应拒绝修改创建时间")
	}
}
