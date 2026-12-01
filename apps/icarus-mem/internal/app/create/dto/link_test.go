package dto

import (
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestLinkCreateRequestModel(t *testing.T) {
	fromID := "01900000-0000-7000-8000-000000000001"
	toID := "01900000-0000-7000-8000-000000000002"
	ref := "msg-1"

	item, err := LinkCreateRequest{
		FromKind:    "memory",
		FromRef:     fromID,
		ToKind:      "channel",
		ToRef:       toID,
		Category:    "membership",
		Description: " 归属主题 ",
		Source:      " conversation ",
		SourceRef:   &ref,
	}.Model()
	if err != nil {
		t.Fatalf("合法 link 请求转换失败: %v", err)
	}
	if item.Description != "归属主题" || item.Source != "conversation" || item.Status != "active" || item.FromRef.String() != fromID {
		t.Fatalf("转换结果异常: %+v", item)
	}

	// 同 UUID 但不同 kind（理论上 UUIDv7 全局唯一，但模型允许跨表比较）不允许仅在同 kind 时构成自环
	if _, err := (LinkCreateRequest{
		FromKind: "memory", FromRef: fromID, ToKind: "channel", ToRef: fromID,
		Category: "membership", Description: "d", Source: "s",
	}).Model(); err != nil {
		t.Fatalf("不同 kind 不应被判为自环: %v", err)
	}

	nilRef := "bad\x00ref"
	cases := map[string]struct {
		req  LinkCreateRequest
		path string
	}{
		"非法 from_kind": {LinkCreateRequest{FromKind: "entity", FromRef: fromID, ToKind: "channel", ToRef: toID, Category: "membership", Description: "d", Source: "s"}, "from_kind"},
		"非法 to_kind":   {LinkCreateRequest{FromKind: "memory", FromRef: fromID, ToKind: "bad", ToRef: toID, Category: "membership", Description: "d", Source: "s"}, "to_kind"},
		"零值 from_ref":  {LinkCreateRequest{FromKind: "memory", FromRef: uuid.Nil.String(), ToKind: "channel", ToRef: toID, Category: "membership", Description: "d", Source: "s"}, "from_ref"},
		"非法 to_ref":    {LinkCreateRequest{FromKind: "memory", FromRef: fromID, ToKind: "channel", ToRef: "bad-uuid", Category: "membership", Description: "d", Source: "s"}, "to_ref"},
		"自环拦截":         {LinkCreateRequest{FromKind: "memory", FromRef: fromID, ToKind: "memory", ToRef: fromID, Category: "related", Description: "d", Source: "s"}, "to_ref"},
		"非法 category":  {LinkCreateRequest{FromKind: "memory", FromRef: fromID, ToKind: "channel", ToRef: toID, Category: "unknown", Description: "d", Source: "s"}, "category"},
		"空白 desc":      {LinkCreateRequest{FromKind: "memory", FromRef: fromID, ToKind: "channel", ToRef: toID, Category: "membership", Description: " ", Source: "s"}, "description"},
		"空白 source":    {LinkCreateRequest{FromKind: "memory", FromRef: fromID, ToKind: "channel", ToRef: toID, Category: "membership", Description: "d", Source: " "}, "source"},
		"source_ref NUL": {LinkCreateRequest{FromKind: "memory", FromRef: fromID, ToKind: "channel", ToRef: toID, Category: "membership", Description: "d", Source: "s", SourceRef: &nilRef}, "source_ref"},
	}

	for name, tc := range cases {
		_, err := tc.req.Model()
		var failure *CreateError
		if !errors.As(err, &failure) || failure.Stage != "validate" || failure.Outcome != "not_applied" || len(failure.Issues) == 0 || failure.Issues[0].Path != tc.path {
			t.Fatalf("%s 期望 CreateError(path=%s)，实际 %#v", name, tc.path, err)
		}
	}
}
