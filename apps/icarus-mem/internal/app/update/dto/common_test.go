package dto

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
)

func TestParseUpdateID(t *testing.T) {
	id := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	got, err := ParseUpdateID("event", id.String())
	if err != nil || got != id {
		t.Fatalf("合法 UUID 解析失败: got=%v err=%v", got, err)
	}
	for _, raw := range []string{"", " ", "bad", uuid.Nil.String(), id.String() + "\x00"} {
		_, err := ParseUpdateID("event", raw)
		code, _, details, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
		det, ok := details.(*UpdateError)
		if code != apperr.CodeInvalidArgument || !ok || det.Stage != "validate" || det.Outcome != "not_applied" || len(det.Issues) == 0 || det.Issues[0].Path != "id" {
			t.Fatalf("非法 ID %q 期望 100001 + UpdateError, got code=%d details=%#v err=%v", raw, code, details, err)
		}
	}
}

func TestCommonStrictDecodingAndMetadataGuards(t *testing.T) {
	id1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")

	// 空请求体 / 缺 items -> 100002
	for _, body := range []string{"", "   ", `{}`} {
		_, err := DecodeBatchItems("event", strings.NewReader(body))
		code, _, _, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
		if code != apperr.CodeMissingArgument {
			t.Fatalf("body=%q 期望 100002, got %d (%v)", body, code, err)
		}
	}

	// 语法错 / 未知字段 / 尾随 JSON -> 100003
	for _, body := range []string{"{", `{"items":[],"extra":1}`, `{"items":[]}{}`} {
		_, err := DecodeBatchItems("event", strings.NewReader(body))
		code, _, _, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
		if code != apperr.CodeInvalidRequestBody {
			t.Fatalf("body=%q 期望 100003, got %d (%v)", body, code, err)
		}
	}

	// items 为 null / [] / >100 -> 100001
	tooMany := make([]map[string]any, 101)
	for i := range tooMany {
		tooMany[i] = map[string]any{"id": uuid.Must(uuid.NewV7()).String(), "content": "x"}
	}
	tooManyJSON, _ := json.Marshal(map[string]any{"items": tooMany})
	for _, body := range []string{`{"items":null}`, `{"items":[]}`, string(tooManyJSON)} {
		_, err := DecodeBatchItems("event", strings.NewReader(body))
		code, _, _, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
		if code != apperr.CodeInvalidArgument {
			t.Fatalf("body=%q 期望 100001, got %d (%v)", body, code, err)
		}
	}

	// 禁止通过 PATCH 将 status 设为 deleted -> 100001
	_, err := DecodeEventUpdate(id1, strings.NewReader(`{"status":"deleted"}`))
	code, _, _, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
	if code != apperr.CodeInvalidArgument {
		t.Fatalf("PATCH status=deleted 期望 100001, got %d (%v)", code, err)
	}

	// 禁止传入受保护字段 kind / use_count / last_used_at / created_at / updated_at -> 100003
	for _, body := range []string{
		`{"kind":"rule"}`,
		`{"use_count":5}`,
		`{"last_used_at":"2026-01-01T00:00:00Z"}`,
		`{"created_at":"2026-01-01T00:00:00Z"}`,
		`{"updated_at":"2026-01-01T00:00:00Z"}`,
	} {
		_, err := DecodeEventUpdate(id1, strings.NewReader(body))
		code, _, _, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
		if code != apperr.CodeInvalidRequestBody {
			t.Fatalf("受保护字段 %s 期望 100003, got %d (%v)", body, code, err)
		}
	}

	// 空更新 -> 100001
	_, err = DecodeEventUpdate(id1, strings.NewReader(`{}`))
	code, _, _, _ = apperr.Resolve(err, apperr.CodeMemoryNotFound)
	if code != apperr.CodeInvalidArgument {
		t.Fatalf("空更新期望 100001, got %d (%v)", code, err)
	}
}
