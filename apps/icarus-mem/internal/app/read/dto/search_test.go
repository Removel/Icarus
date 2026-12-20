package dto

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
)

func TestSearchModeDecode(t *testing.T) {
	for _, tc := range []struct {
		mode string
		want string
	}{
		{"", "hybrid"},
		{`,"mode":"keyword"`, "keyword"},
		{`,"mode":"vector"`, "vector"},
		{`,"mode":"hybrid"`, "hybrid"},
	} {
		req, err := DecodeSearchRequest(strings.NewReader(`{"query":"部署"` + tc.mode + `}`))
		if err != nil {
			t.Fatalf("合法搜索模式被拒绝: %s: %v", tc.want, err)
		}
		if req.Mode != tc.want {
			t.Fatalf("mode=%q, want %q", req.Mode, tc.want)
		}
	}
	for _, mode := range []string{`""`, `null`, `"bad"`, `1`, `true`} {
		_, err := DecodeSearchRequest(strings.NewReader(`{"query":"部署","mode":` + mode + `}`))
		code, _, _, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
		if code != apperr.CodeInvalidArgument {
			t.Fatalf("非法模式 %s 未返回参数错误: %v", mode, err)
		}
	}
	for _, mode := range []string{"keyword", "vector", "hybrid"} {
		if _, err := DecodeSearchRequest(strings.NewReader(`{"query":"部署","mode":"` + mode + `","query_embedding":null}`)); err == nil {
			t.Fatalf("%s 不得接受外部向量", mode)
		}
	}
}

func TestSearchRejectsExternalEmbedding(t *testing.T) {
	for _, value := range []string{`null`, `[0.1,0.2]`} {
		if _, err := DecodeSearchRequest(strings.NewReader(`{"query":"PG","query_embedding":` + value + `}`)); err == nil {
			t.Fatalf("不应接受外部查询向量: %s", value)
		}
	}
}

func TestShallowRecallAndSearchDTO(t *testing.T) {
	chID := uuid.MustParse("019b6fc0-0000-7000-8000-000000000031")

	// ShallowRecall 默认值
	sr, err := DecodeShallowRecallRequest(strings.NewReader(`{"channel_id":"` + chID.String() + `","mode":"bootstrap"}`))
	if err != nil || sr.TopK != 20 || sr.ExpandHops != 0 || sr.VecWeight != 0.7 || sr.TextWeight != 0.3 {
		t.Fatalf("bootstrap 默认值异常: sr=%+v err=%v", sr, err)
	}
	srTurn, err := DecodeShallowRecallRequest(strings.NewReader(`{"channel_id":"` + chID.String() + `","mode":"turn","query":"部署"}`))
	if err != nil || srTurn.TopK != 10 || srTurn.ExpandHops != 1 {
		t.Fatalf("turn 默认值异常: srTurn=%+v err=%v", srTurn, err)
	}
	if _, err := DecodeShallowRecallRequest(strings.NewReader(`{"channel_id":"` + chID.String() + `","mode":"bad"}`)); err == nil {
		t.Fatal("非法 mode 必须报错")
	}

	// Search 必须传非空 query
	_, err = DecodeSearchRequest(strings.NewReader(`{}`))
	code, _, _, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
	if code != apperr.CodeInvalidArgument {
		t.Fatalf("空查询与空向量期望 100001, got %d", code)
	}

	// Search tags 与非 knowledge kinds 冲突 -> 100001
	_, err = DecodeSearchRequest(strings.NewReader(`{"query":"部署","kinds":["event"],"tags":["go"]}`))
	code, _, _, _ = apperr.Resolve(err, apperr.CodeMemoryNotFound)
	if code != apperr.CodeInvalidArgument {
		t.Fatalf("tags 配 event 期望 100001, got %d", code)
	}

	for _, raw := range []string{
		`{"query":"星野","kinds":["entity"],"entity_view":"other"}`,
		`{"query":"星野","kinds":["event"],"entity_view":"person"}`,
	} {
		if _, err := DecodeSearchRequest(strings.NewReader(raw)); err == nil {
			t.Fatalf("不应忽略无效实体筛选：%s", raw)
		}
	}

	// Search 权重全为 0 或负数 -> 100001
	_, err = DecodeSearchRequest(strings.NewReader(`{"query":"部署","vec_weight":0,"text_weight":0}`))
	code, _, _, _ = apperr.Resolve(err, apperr.CodeMemoryNotFound)
	if code != apperr.CodeInvalidArgument {
		t.Fatalf("权重全 0 期望 100001, got %d", code)
	}

	// 合法关键词、筛选及权重覆盖
	valid, err := DecodeSearchRequest(strings.NewReader(`{"query":"PG","kinds":["event","knowledge"],"tiers":["short"],"tags":["db"],"vec_weight":0.5,"text_weight":0.5,"top_k":15}`))
	if err != nil || valid.QueryEmbedding != nil || len(valid.Kinds) != 2 || valid.TopK != 15 || valid.VecWeight != 0.5 {
		t.Fatalf("合法 Search 解码失败: valid=%+v err=%v", valid, err)
	}
}
