package dto

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
)

func TestKnowledgeUpdateDecode(t *testing.T) {
	id1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")

	// 禁止传 document_path / document_revision / content_hash -> 100003
	for _, body := range []string{
		`{"document_path":"a.md"}`,
		`{"document_revision":"abc"}`,
		`{"content_hash":"sha256:123"}`,
	} {
		_, err := DecodeKnowledgeUpdate(id1, strings.NewReader(body), false)
		code, _, _, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
		if code != apperr.CodeInvalidRequestBody {
			t.Fatalf("%s 期望 100003, got %d (%v)", body, code, err)
		}
	}

	// tags: null 拒绝 -> 100001
	_, err := DecodeKnowledgeUpdate(id1, strings.NewReader(`{"tags":null}`), false)
	code, _, _, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
	if code != apperr.CodeInvalidArgument {
		t.Fatalf("tags=null 期望 100001, got %d", code)
	}

	// tags: [] 去重合法
	plan, err := DecodeKnowledgeUpdate(id1, strings.NewReader(`{"tags":[" go ","go",""]}`), false)
	if err != nil {
		t.Fatalf("tags 去重更新失败: %v", err)
	}
	tags, ok := plan.DetailFields["tags"].([]string)
	if !ok || len(tags) != 1 || tags[0] != "go" {
		t.Fatalf("tags 规范化异常: %#v", plan.DetailFields["tags"])
	}

	// 单条带文件时允许空 JSON/空 metadata
	fileOnlyPlan, err := DecodeKnowledgeUpdate(id1, nil, true)
	if err != nil || len(fileOnlyPlan.MemoryFields) != 0 || len(fileOnlyPlan.DetailFields) != 0 {
		t.Fatalf("带文件时应允许空 metadata: plan=%+v err=%v", fileOnlyPlan, err)
	}
	if _, err := DecodeKnowledgeUpdate(id1, nil, false); err == nil {
		t.Fatal("无文件且无 metadata 时必须报错")
	}
}
