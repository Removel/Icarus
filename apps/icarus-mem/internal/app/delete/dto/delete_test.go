package dto

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
)

func TestParseDeleteID(t *testing.T) {
	id := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	got, err := ParseDeleteID("memory", id.String())
	if err != nil || got != id {
		t.Fatalf("合法 UUID 解析失败: got=%v err=%v", got, err)
	}

	for _, raw := range []string{"", "   ", "not-a-uuid", uuid.Nil.String(), id.String() + "\x00"} {
		_, err := ParseDeleteID("memory", raw)
		code, _, details, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
		det, ok := details.(*DeleteError)
		if code != apperr.CodeInvalidArgument || !ok || det.Stage != "validate" || det.Outcome != "not_applied" || len(det.Issues) == 0 || det.Issues[0].Path != "id" {
			t.Fatalf("非法 ID %q 期望 100001 + DeleteError, got code=%d details=%#v err=%v", raw, code, details, err)
		}
	}
}

func TestDecodeDeleteBatchIDs(t *testing.T) {
	id1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	id2 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000012")

	// 1. 缺失请求体或 ids 字段 -> 100002
	for _, body := range []string{"", "   ", `{}`} {
		_, err := DecodeDeleteBatchIDs("memory", strings.NewReader(body))
		code, _, details, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
		if code != apperr.CodeMissingArgument || details == nil {
			t.Fatalf("body=%q 期望 100002, got code=%d details=%#v err=%v", body, code, details, err)
		}
	}

	// 2. JSON 语法错误、未知字段、尾随内容 -> 100003
	for _, body := range []string{"{", `{"ids":[],"extra":1}`, `{"ids":["` + id1.String() + `"]}{}`} {
		_, err := DecodeDeleteBatchIDs("memory", strings.NewReader(body))
		code, _, details, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
		if code != apperr.CodeInvalidRequestBody || details == nil {
			t.Fatalf("body=%q 期望 100003, got code=%d details=%#v err=%v", body, code, details, err)
		}
	}

	// 3. ids 为 null / 空 / >100 / 非法元素 / 零值 UUID / 批内重复 -> 100001
	tooMany := make([]string, 101)
	for i := range tooMany {
		tooMany[i] = uuid.Must(uuid.NewV7()).String()
	}
	tooManyJSON, _ := json.Marshal(map[string]any{"ids": tooMany})

	invalidBodies := []string{
		`{"ids":null}`,
		`{"ids":[]}`,
		`{"ids":{}}`,
		`{"ids":["bad-uuid"]}`,
		`{"ids":[123]}`,
		`{"ids":[null]}`,
		`{"ids":["` + uuid.Nil.String() + `"]}`,
		string(tooManyJSON),
	}
	for _, body := range invalidBodies {
		_, err := DecodeDeleteBatchIDs("channel", strings.NewReader(body))
		code, _, details, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
		if code != apperr.CodeInvalidArgument || details == nil {
			t.Fatalf("body=%q 期望 100001, got code=%d details=%#v err=%v", body, code, details, err)
		}
	}

	// 4. 批内重复 ID 精确定位后出现的 ids[2]
	dupBody := `{"ids":["` + id1.String() + `","` + id2.String() + `","` + id1.String() + `"]}`
	_, err := DecodeDeleteBatchIDs("link", strings.NewReader(dupBody))
	code, _, details, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
	det, ok := details.(*DeleteError)
	if code != apperr.CodeInvalidArgument || !ok || len(det.Issues) != 1 || det.Issues[0].Path != "ids[2]" || det.Issues[0].Index == nil || *det.Issues[0].Index != 2 {
		t.Fatalf("批内重复期望定位 ids[2]: code=%d det=%#v", code, det)
	}

	// 5. 合法输入保序返回
	got, err := DecodeDeleteBatchIDs("memory", strings.NewReader(`{"ids":["`+id2.String()+`","`+id1.String()+`"]}`))
	if err != nil || len(got) != 2 || got[0] != id2 || got[1] != id1 {
		t.Fatalf("合法输入解析失败: got=%v err=%v", got, err)
	}
}

func TestDeleteResponseJSON(t *testing.T) {
	id := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	resp := DeleteResponse{
		DeletedIDs:           []uuid.UUID{id},
		CascadedLinkIDs:      []uuid.UUID{},
		BrokenEvolutionLinks: []BrokenEvolutionLink{},
	}
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, `"cascaded_link_ids":[]`) || !strings.Contains(text, `"broken_evolution_links":[]`) || strings.Contains(text, `"document_revision"`) {
		t.Fatalf("JSON 序列化格式不符合契约: %s", text)
	}
}
