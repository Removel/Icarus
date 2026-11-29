package knowledge

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

func TestKnowledgeRequestFields(t *testing.T) {
	id := uuid.New()
	input := KnowledgeCreateRequest{MemoryID: id.String(), Title: "标题", Description: "简述", Tags: []string{" a ", "", "a"}, DocumentPath: "wiki/a.md", DocumentRevision: strings.Repeat("a", 64), ContentHash: "sha256:abc"}
	item, err := input.Model()
	if err != nil || item.MemoryID != id || len(item.Tags) != 1 || item.Tags[0] != "a" {
		t.Fatalf("登记规范化失败: %+v %v", item, err)
	}
	for _, invalid := range []string{"/tmp/a", "../a", "a/../../b", `C:\wiki\a`, `\\server\a`} {
		input.DocumentPath = invalid
		if _, err := input.Model(); err == nil {
			t.Fatalf("接受越界路径 %q", invalid)
		}
	}
	fields, err := (KnowledgeUpdateRequest{Tags: json.RawMessage(`[]`)}).Fields()
	if err != nil || fields["tags"].(pq.StringArray) == nil {
		t.Fatalf("空标签不能是 nil: %v", err)
	}
}
