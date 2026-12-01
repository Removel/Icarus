package graphstore

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/FalkorDB/falkordb-go/v2"
	"github.com/google/uuid"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
)

type sampleNode struct {
	ID        uuid.UUID  `graph:"id,id"`
	Kind      string     `json:"kind"`
	Score     float32    `graph:"score"`
	Count     int32      `graph:"count"`
	Active    bool       `graph:"active"`
	Tags      []string   `graph:"tags,omitempty"`
	Note      *string    `graph:"note,omitempty"`
	CreatedAt time.Time  `graph:"created_at"`
	UpdatedAt *time.Time `graph:"updated_at,omitempty"`
	Ignored   string     `graph:"-"`
}

func (sampleNode) GraphLabel() string { return "Sample" }

type plainNode struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type multiIDNode struct {
	A string `graph:"a,id"`
	B string `graph:"b,id"`
}

type sampleEdgeProps struct {
	ID          uuid.UUID `graph:"id,id"`
	Category    string    `graph:"category"`
	Weight      float64   `graph:"weight"`
	Description *string   `graph:"description,omitempty"`
}

func TestResolveNodeLabel(t *testing.T) {
	label, err := resolveNodeLabel[sampleNode]("")
	if err != nil || label != "Sample" {
		t.Fatalf("期望 Sample，实际 (%q, %v)", label, err)
	}
	label, err = resolveNodeLabel[*sampleNode]("")
	if err != nil || label != "Sample" {
		t.Fatalf("指针类型应也能解析 GraphLabel，实际 (%q, %v)", label, err)
	}
	if _, err := resolveNodeLabel[plainNode](""); !errors.Is(err, apperr.ErrInvalidGraphIdentifier) {
		t.Fatalf("未实现 GraphNoder 且无显式 label 期望 ErrInvalidGraphIdentifier，实际 %v", err)
	}
	label, err = resolveNodeLabel[plainNode]("CustomLabel")
	if err != nil || label != "CustomLabel" {
		t.Fatalf("显式 label 应覆盖默认，实际 (%q, %v)", label, err)
	}
	if _, err := resolveNodeLabel[sampleNode]("bad label"); !errors.Is(err, apperr.ErrInvalidGraphIdentifier) {
		t.Fatalf("非法显式 label 应拒绝，实际 %v", err)
	}
}

func TestEncodeDecodeNodeRoundTrip(t *testing.T) {
	id := uuid.MustParse("01900000-0000-7000-8000-000000000010")
	created := time.Date(2026, 12, 1, 8, 30, 0, 0, time.UTC)
	note := "备注"
	input := sampleNode{
		ID:        id,
		Kind:      "entity",
		Score:     0.75,
		Count:     7,
		Active:    true,
		Tags:      []string{"t1", "t2"},
		Note:      &note,
		CreatedAt: created,
		Ignored:   "secret-do-not-store",
	}

	idProp, idVal, props, err := encodeNodeProps(input, true)
	if err != nil {
		t.Fatalf("编码节点失败: %v", err)
	}
	if idProp != "id" || idVal != id.String() {
		t.Fatalf("主键错误: %s=%#v", idProp, idVal)
	}
	if _, hasIgnored := props["Ignored"]; hasIgnored {
		t.Fatal("graph:\"-\" 字段不应被编码")
	}
	if _, hasUpdated := props["updated_at"]; hasUpdated {
		t.Fatal("nil 指针 omitempty 字段不应被编码")
	}

	fNode := falkordb.NodeNew([]string{"Sample"}, "", map[string]any{
		"id":         id.String(),
		"kind":       "entity",
		"score":      float64(0.75),
		"count":      int64(7),
		"active":     true,
		"tags":       []any{"t1", "t2"},
		"note":       "备注",
		"created_at": created.Format(time.RFC3339Nano),
	})
	decoded, err := decodeNode[sampleNode](fNode)
	if err != nil {
		t.Fatalf("解码节点失败: %v", err)
	}
	if decoded.ID != input.ID || decoded.Kind != input.Kind || decoded.Score != input.Score ||
		decoded.Count != input.Count || decoded.Active != input.Active ||
		!reflect.DeepEqual(decoded.Tags, input.Tags) || decoded.Note == nil || *decoded.Note != note ||
		!decoded.CreatedAt.Equal(created) || decoded.UpdatedAt != nil || decoded.Ignored != "" {
		t.Fatalf("往返解码不一致: got=%+v want=%+v", decoded, input)
	}

	// 验证多个 ,id 标记与缺失/零值主键被拦截
	if _, _, _, err := encodeNodeProps(multiIDNode{A: "1", B: "2"}, true); err == nil {
		t.Fatal("多个 ,id 字段必须被拒绝")
	}
	zeroID := input
	zeroID.ID = uuid.Nil
	if _, _, _, err := encodeNodeProps(zeroID, true); err == nil {
		t.Fatal("空 UUID 主键必须被拒绝")
	}
}

func TestDecodeEdgeRoundTrip(t *testing.T) {
	id := uuid.MustParse("01900000-0000-7000-8000-000000000022")
	edge := falkordb.EdgeNew("RELATED", nil, nil, map[string]any{
		"id":       id.String(),
		"category": "related",
		"weight":   float64(0.9),
	})
	got, err := decodeEdge[sampleEdgeProps](edge)
	if err != nil {
		t.Fatalf("解码边失败: %v", err)
	}
	if got.ID != id || got.Category != "related" || got.Weight != 0.9 || got.Description != nil {
		t.Fatalf("边属性解码错误: %+v", got)
	}

	badEdge := falkordb.EdgeNew("RELATED", nil, nil, map[string]any{
		"id":       "not-a-uuid",
		"category": "related",
	})
	if _, err := decodeEdge[sampleEdgeProps](badEdge); err == nil {
		t.Fatal("非法 UUID 字符串解码应失败")
	}
}
