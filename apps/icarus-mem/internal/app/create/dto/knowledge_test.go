package dto

import (
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"testing"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"gorm.io/gorm"
)

func TestKnowledgeCreateRequestModels(t *testing.T) {
	for _, tc := range []struct {
		name         string
		fields       string
		explicitPath string
		tags         pq.StringArray
	}{
		{"omitted path", `"tags":[" alpha ","beta","alpha"," "," beta ","Alpha"]`, "", pq.StringArray{"alpha", "beta", "Alpha"}},
		{"explicit path", `"document_path":"icarus-mem/summaries/a.md"`, "icarus-mem/summaries/a.md", pq.StringArray{}},
		{"normalized path", `"document_path":"icarus-mem//summaries/./a.md"`, "icarus-mem/summaries/a.md", pq.StringArray{}},
		{"null path and tags", `"document_path":null,"tags":null`, "", pq.StringArray{}},
		{"empty tags", `"tags":[]`, "", pq.StringArray{}},
		{"blank tags", `"tags":[" ","\t"]`, "", pq.StringArray{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var request KnowledgeCreateRequest
			if err := json.Unmarshal([]byte(`{"title":" 知识标题 ","description":" 知识摘要 ","importance":0,"source_trust":1,"source":"conversation","decay_days":null,`+tc.fields+`}`), &request); err != nil {
				t.Fatal(err)
			}
			metadata, detail, explicitPath, err := request.Models()
			if err != nil {
				t.Fatal(err)
			}
			if metadata.Kind != "knowledge" || metadata.Tier != "long" || metadata.Status != "active" || metadata.Importance != 0 || metadata.SourceTrust != 1 || metadata.Source != "conversation" || metadata.DecayDays != nil || metadata.Embedding != nil {
				t.Fatalf("知识创建策略或显式零值、null 不正确: %+v", metadata)
			}
			if detail.Title != "知识标题" || detail.Description != "知识摘要" || !reflect.DeepEqual(detail.Tags, tc.tags) {
				t.Fatalf("标题、摘要或标签清洗不正确: %+v", detail)
			}
			if metadata.ID != uuid.Nil || detail.MemoryID != uuid.Nil || detail.DocumentPath != "" || detail.DocumentRevision != "" || detail.ContentHash != "" {
				t.Fatalf("身份和文档版本应由编排层回填: %+v %+v", metadata, detail)
			}
			if tc.explicitPath == "" {
				if explicitPath != nil {
					t.Fatalf("省略或 null 路径应保持 nil: %q", *explicitPath)
				}
			} else if explicitPath == nil || *explicitPath != tc.explicitPath {
				t.Fatalf("显式路径未规范化: %v", explicitPath)
			}
		})
	}
}

func TestKnowledgeCreateRequestMetadata(t *testing.T) {
	var request KnowledgeCreateRequest
	if err := json.Unmarshal([]byte(`{"title":"知识标题","description":"知识摘要","importance":0.5,"source_trust":0.75,"source":"upload","source_ref":"document-1","decay_days":30,"embedding":[0,0.25,-1]}`), &request); err != nil {
		t.Fatal(err)
	}
	metadata, _, _, err := request.Models()
	if err != nil {
		t.Fatal(err)
	}
	if metadata.Importance != 0.5 || metadata.SourceTrust != 0.75 || metadata.Source != "upload" || metadata.SourceRef == nil || *metadata.SourceRef != "document-1" || metadata.DecayDays == nil || *metadata.DecayDays != 30 || metadata.Embedding == nil || !reflect.DeepEqual(metadata.Embedding.Slice(), []float32{0, 0.25, -1}) {
		t.Fatalf("通用元数据未正确转换: %+v", metadata)
	}
}

func TestKnowledgeCreateRequestValidation(t *testing.T) {
	for _, tc := range []struct {
		field string
		value string
	}{
		{"title", ""}, {"title", `" \t "`}, {"title", `"a\u0000b"`},
		{"description", ""}, {"description", `" \n "`}, {"description", `"a\u0000b"`},
		{"tags", `["ok","a\u0000b"]`},
		{"document_path", `""`}, {"document_path", `"   "`},
		{"document_path", `"/etc/passwd"`}, {"document_path", `"../a"`},
		{"document_path", `".git/HEAD"`}, {"document_path", `".icarus-mem/x"`},
		{"document_path", `"a\u0000b.md"`},
		{"importance", ""}, {"importance", `null`}, {"importance", `-0.1`}, {"importance", `1.1`},
		{"source_trust", ""}, {"source_trust", `null`}, {"source_trust", `-0.1`}, {"source_trust", `1.1`},
		{"source", ""}, {"source", `" "`}, {"source", `"a\u0000b"`},
		{"source_ref", `"a\u0000b"`},
		{"decay_days", ""}, {"decay_days", `0`}, {"decay_days", `-1`}, {"decay_days", `"30"`}, {"decay_days", `1e100`},
		{"embedding", `[]`}, {"embedding", `[null]`}, {"embedding", `["1"]`}, {"embedding", `[1e100]`}, {"embedding", `{}`},
	} {
		t.Run(tc.field+"/"+tc.value, func(t *testing.T) {
			var fields map[string]json.RawMessage
			if err := json.Unmarshal([]byte(`{"title":"知识标题","description":"知识摘要","importance":0,"source_trust":1,"source":"conversation","decay_days":null}`), &fields); err != nil {
				t.Fatal(err)
			}
			if tc.value == "" {
				delete(fields, tc.field)
			} else {
				fields[tc.field] = json.RawMessage(tc.value)
			}
			body, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			var request KnowledgeCreateRequest
			if err := json.Unmarshal(body, &request); err != nil {
				t.Fatal(err)
			}
			metadata, detail, explicitPath, err := request.Models()
			var failure *CreateError
			if !errors.As(err, &failure) || !errors.Is(err, gorm.ErrInvalidData) || failure.Stage != "validate" || failure.Outcome != "not_applied" || len(failure.Issues) != 1 {
				t.Fatalf("应返回单字段创建校验错误: %#v", err)
			}
			issue := failure.Issues[0]
			if issue.ObjectType != "knowledge" || issue.Path != tc.field || issue.Reason == "" {
				t.Fatalf("错误未准确定位知识字段: %+v", issue)
			}
			if metadata != nil || detail != nil || explicitPath != nil {
				t.Fatalf("校验失败不应返回可用模型或路径: %+v %+v %v", metadata, detail, explicitPath)
			}
		})
	}
}

func TestKnowledgeCreateRequestCollectsIssues(t *testing.T) {
	nan, infinity := float32(math.NaN()), float32(math.Inf(1))
	request := KnowledgeCreateRequest{Importance: &nan, SourceTrust: &infinity}
	_, _, _, err := request.Models()
	var failure *CreateError
	if !errors.As(err, &failure) || len(failure.Issues) != 6 {
		t.Fatalf("应收集所有知识字段及非有限评分错误: %#v", err)
	}
	paths := make(map[string]bool)
	for _, issue := range failure.Issues {
		if issue.ObjectType != "knowledge" {
			t.Fatalf("公共元数据错误也应标记知识类型: %+v", issue)
		}
		paths[issue.Path] = true
	}
	for _, path := range []string{"title", "description", "importance", "source_trust", "source", "decay_days"} {
		if !paths[path] {
			t.Errorf("未收集字段错误: %s", path)
		}
	}
}
