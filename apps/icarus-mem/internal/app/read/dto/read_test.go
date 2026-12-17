package dto

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
)

func TestBatchGetAndKnowledgeContentDTO(t *testing.T) {
	id1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")

	if _, err := ParseReadID("knowledge", "bad-id"); err == nil {
		t.Fatal("非法 UUID 必须报错")
	}

	// 缺失 body / 缺 ids -> 100002
	for _, body := range []string{"", `{}`} {
		_, err := DecodeBatchGetRequest(strings.NewReader(body))
		code, _, _, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
		if code != apperr.CodeMissingArgument {
			t.Fatalf("body=%q 期望 100002, got %d", body, code)
		}
	}

	// 重复 id -> 100001
	_, err := DecodeBatchGetRequest(strings.NewReader(`{"ids":["` + id1.String() + `","` + id1.String() + `"]}`))
	code, _, details, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
	det, ok := details.(*ReadError)
	if code != apperr.CodeInvalidArgument || !ok || det.Issues[0].Path != "ids[1]" {
		t.Fatalf("重复 ID 期望 100001 + ids[1]: code=%d det=%#v", code, det)
	}

	req, err := DecodeBatchGetRequest(strings.NewReader(`{"ids":["` + id1.String() + `"],"include_archived":true,"include_links":true}`))
	if err != nil || len(req.IDs) != 1 || !req.IncludeArchived || !req.IncludeLinks {
		t.Fatalf("合法 BatchGet 解码失败: req=%+v err=%v", req, err)
	}

	// include_links=true 但无边时必须序列化为 "links":[]；include_links=false 时省略
	emptyLinks := []link.LinkResponse{}
	withEmpty, err := json.Marshal(AggregatedMemoryItem{Links: &emptyLinks})
	if err != nil || !strings.Contains(string(withEmpty), `"links":[]`) {
		t.Fatalf("include_links=true 无边时必须输出 links:[]: %s (%v)", withEmpty, err)
	}
	withoutLinks, err := json.Marshal(AggregatedMemoryItem{Links: nil})
	if err != nil || strings.Contains(string(withoutLinks), `"links"`) {
		t.Fatalf("include_links=false 时应省略 links: %s (%v)", withoutLinks, err)
	}
}
