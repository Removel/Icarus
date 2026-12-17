package dto

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

func TestCreateMetadataValidation(t *testing.T) {
	zero, trust := float32(0), float32(1)
	request := memory.MemoryCreateRequest{Kind: "rule", Importance: &zero, SourceTrust: &trust, Source: "conversation", DecayDays: json.RawMessage("null")}
	if issues := validateCreateMetadata(request); len(issues) != 0 {
		t.Fatalf("显式零值和 null 应通过公共校验: %+v", issues)
	}
	request.Importance, request.DecayDays = nil, nil
	issues := validateCreateMetadata(request)
	if len(issues) != 2 || issues[0].ObjectType != "rule" || issues[0].Path != "importance" || issues[1].Path != "decay_days" {
		t.Fatalf("公共校验必须保留对象类型和漏传字段: %+v", issues)
	}
}

func TestDecodeStrictRawSlice(t *testing.T) {
	elems, isNull, issue := DecodeStrictRawSlice(nil, "record", "events")
	if len(elems) != 0 || isNull || issue != nil {
		t.Fatalf("omitted slice = (%v, %v, %+v)", elems, isNull, issue)
	}

	_, isNull, issue = DecodeStrictRawSlice(json.RawMessage(" null "), "record", "events")
	if !isNull || issue == nil || issue.Path != "events" {
		t.Fatalf("explicit null = (%v, %+v)", isNull, issue)
	}

	_, isNull, issue = DecodeStrictRawSlice(json.RawMessage(`{"a":1}`), "record", "events")
	if isNull || issue == nil || issue.Path != "events" {
		t.Fatalf("non-array = (%v, %+v)", isNull, issue)
	}

	elems, isNull, issue = DecodeStrictRawSlice(json.RawMessage(`[{"ref":"a"},{"ref":"b"}]`), "record", "events")
	if isNull || issue != nil || len(elems) != 2 {
		t.Fatalf("valid array = (%d, %v, %+v)", len(elems), isNull, issue)
	}
}

func TestValidateRecordTopContextAndRef(t *testing.T) {
	chID := "019b6fc0-0000-7000-8000-000000000001"
	id, ref, issues := ValidateRecordTopContext(chID, " conv-1 ", "record")
	if id.String() != chID || ref != "conv-1" || len(issues) != 0 {
		t.Fatalf("valid top context = (%s, %q, %+v)", id, ref, issues)
	}

	for _, tc := range []struct {
		name      string
		ch        string
		srcRef    string
		wantPaths []string
	}{
		{"empty both", "", " ", []string{"channel_id", "source_ref"}},
		{"invalid uuid and nul", "not-uuid", "a\x00b", []string{"channel_id", "source_ref"}},
		{"nil uuid", uuid.Nil.String(), "ok", []string{"channel_id"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, got := ValidateRecordTopContext(tc.ch, tc.srcRef, "record")
			if len(got) != len(tc.wantPaths) {
				t.Fatalf("issues = %+v", got)
			}
			for i, path := range tc.wantPaths {
				if got[i].Path != path || got[i].ObjectType != "record" {
					t.Fatalf("issue[%d] = %+v, want path %s", i, got[i], path)
				}
			}
		})
	}

	seen := make(map[string]int)
	idx0 := 0
	if got, ok := ValidateRecordRef(strings.Repeat("字", 64), "event", "events[0].ref", &idx0, seen); !ok || len(got) != 0 {
		t.Fatalf("64 runes ref failed: %+v", got)
	}
	if got, ok := ValidateRecordRef(strings.Repeat("字", 65), "event", "events[0].ref", &idx0, seen); ok || len(got) == 0 {
		t.Fatalf("65 runes ref should fail")
	}
	if got, ok := ValidateRecordRef("dup_ref", "event", "events[0].ref", &idx0, seen); !ok || len(got) != 0 {
		t.Fatalf("first dup_ref failed: %+v", got)
	}
	idx1 := 1
	if got, ok := ValidateRecordRef("dup_ref", "rule", "rules[1].ref", &idx1, seen); ok || len(got) != 1 || got[0].Path != "rules[1].ref" {
		t.Fatalf("duplicate ref = (%v, %+v)", ok, got)
	}
	if got, ok := ValidateRecordRef(" \t", "event", "events[0].ref", &idx0, seen); ok || len(got) == 0 {
		t.Fatalf("blank ref should fail")
	}
	if got, ok := ValidateRecordRef("a\x00b", "event", "events[0].ref", &idx0, seen); ok || len(got) == 0 {
		t.Fatalf("NUL ref should fail")
	}
}

func TestValidateRecordLinks(t *testing.T) {
	strPtr := func(s string) *string { return &s }
	validMem := "019b6fc0-0000-7000-8000-000000000011"
	otherMem := "019b6fc0-0000-7000-8000-000000000012"
	localRefs := map[string]RecordNodeMeta{
		"ent":  {Kind: "entity", NodeType: "entity"},
		"attr": {Kind: "entity", NodeType: "attribute"},
		"evt":  {Kind: "event"},
		"k1":   {Kind: "knowledge"},
	}

	t.Run("endpoint errors and dangling ref and self-loop", func(t *testing.T) {
		links := []RecordLinkRequest{
			{From: RecordEndpointRef{}, To: RecordEndpointRef{Ref: strPtr("ent"), MemoryID: strPtr(validMem)}, Category: "related", Description: "d", Source: "s"},
			{From: RecordEndpointRef{Ref: strPtr("missing")}, To: RecordEndpointRef{MemoryID: strPtr(uuid.Nil.String())}, Category: "bad", Description: " ", Source: "a\x00b"},
			{From: RecordEndpointRef{Ref: strPtr("ent")}, To: RecordEndpointRef{Ref: strPtr("ent")}, Category: "related", Description: "self", Source: "s"},
			{From: RecordEndpointRef{MemoryID: strPtr(validMem)}, To: RecordEndpointRef{MemoryID: strPtr(validMem)}, Category: "related", Description: "self", Source: "s"},
		}
		_, err := ValidateRecordLinks(links, "links", localRefs, false, false)
		if err == nil || err.Stage != "validate" || err.Outcome != "not_applied" || !errors.Is(err.Cause, gorm.ErrInvalidData) {
			t.Fatalf("expected invalid data CreateError, got %+v", err)
		}
		if len(err.Issues) < 8 {
			t.Fatalf("expected all issues collected, got %+v", err.Issues)
		}

		// 显式传 null 同样算字段存在，不能绕过 ref/memory_id 互斥约束。
		epLink, _, decErr := DecodeStrictRecordLink([]byte(`{"from":{"ref":"ent","memory_id":null},"to":{"ref":"attr"},"category":"attribute","description":"d","source":"s"}`))
		if decErr != nil {
			t.Fatal(decErr)
		}
		_, err = ValidateRecordLinks([]RecordLinkRequest{epLink}, "links", localRefs, false, false)
		if err == nil || len(err.Issues) == 0 || err.Issues[0].Path != "links[0].from" {
			t.Fatalf("expected mutual exclusion error for explicit null memory_id, got %+v", err)
		}
	})

	t.Run("static attribute constraints", func(t *testing.T) {
		links := []RecordLinkRequest{
			{From: RecordEndpointRef{Ref: strPtr("evt")}, To: RecordEndpointRef{Ref: strPtr("attr")}, Category: "attribute", Description: "wrong dir", Source: "s"},
			{From: RecordEndpointRef{Ref: strPtr("ent")}, To: RecordEndpointRef{Ref: strPtr("evt")}, Category: "attribute", Description: "wrong kind", Source: "s"},
		}
		_, err := ValidateRecordLinks(links, "links", localRefs, false, false)
		if err == nil || len(err.Issues) != 2 || err.Issues[0].Path != "links[0].from" || err.Issues[1].Path != "links[1].to" {
			t.Fatalf("attribute static issues = %+v", err)
		}
	})

	t.Run("knowledge mode requireAtLeastOneLocal and forbidAttribute", func(t *testing.T) {
		links := []RecordLinkRequest{
			{From: RecordEndpointRef{MemoryID: strPtr(validMem)}, To: RecordEndpointRef{MemoryID: strPtr(otherMem)}, Category: "related", Description: "two existing", Source: "s"},
			{From: RecordEndpointRef{Ref: strPtr("k1")}, To: RecordEndpointRef{MemoryID: strPtr(validMem)}, Category: "attribute", Description: "attr", Source: "s"},
		}
		_, err := ValidateRecordLinks(links, "metadata.links", map[string]RecordNodeMeta{"k1": {Kind: "knowledge"}}, true, true)
		if err == nil || len(err.Issues) != 2 || err.Issues[0].Path != "metadata.links[0]" || err.Issues[1].Path != "metadata.links[1].category" {
			t.Fatalf("knowledge link restrictions = %+v", err)
		}
	})

	t.Run("duplicate link in batch", func(t *testing.T) {
		links := []RecordLinkRequest{
			{From: RecordEndpointRef{Ref: strPtr("ent")}, To: RecordEndpointRef{Ref: strPtr("attr")}, Category: "attribute", Description: "d1", Source: "s"},
			{From: RecordEndpointRef{Ref: strPtr("ent")}, To: RecordEndpointRef{Ref: strPtr("attr")}, Category: "attribute", Description: "d2", Source: "s"},
		}
		_, err := ValidateRecordLinks(links, "links", localRefs, false, false)
		if err == nil || !errors.Is(err.Cause, gorm.ErrDuplicatedKey) || len(err.Issues) != 1 || err.Issues[0].Path != "links[1]" {
			t.Fatalf("duplicate link error = %+v", err)
		}
	})

	t.Run("valid batch", func(t *testing.T) {
		links := []RecordLinkRequest{
			{From: RecordEndpointRef{Ref: strPtr("ent")}, To: RecordEndpointRef{Ref: strPtr("attr")}, Category: "attribute", Description: " attr ", Source: " conv "},
			{From: RecordEndpointRef{Ref: strPtr("evt")}, To: RecordEndpointRef{MemoryID: strPtr(validMem)}, Category: "related", Description: " rel ", Source: " conv "},
		}
		plans, err := ValidateRecordLinks(links, "links", localRefs, false, false)
		if err != nil || len(plans) != 2 || plans[0].Description != "attr" || !plans[0].From.IsLocal || plans[1].To.IsLocal {
			t.Fatalf("plans = %+v, err = %+v", plans, err)
		}
	})
}
