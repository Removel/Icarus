package dto

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"gorm.io/gorm"
)

func TestDecodeRecordCreateRequestStrict(t *testing.T) {
	for _, tc := range []struct {
		name     string
		body     string
		wantCode int
		wantType string
		wantIdx  *int
		wantPath string
	}{
		{"empty body", "", apperr.CodeMissingArgument, "record", nil, ""},
		{"invalid json", "{", apperr.CodeInvalidRequestBody, "record", nil, ""},
		{"trailing json", `{"channel_id":"019b6fc0-0000-7000-8000-000000000001","source_ref":"c"} {}`, apperr.CodeInvalidRequestBody, "record", nil, ""},
		{"unknown top field", `{"channel_id":"019b6fc0-0000-7000-8000-000000000001","source_ref":"c","knowledge":[]}`, apperr.CodeInvalidRequestBody, "record", nil, "knowledge"},
		{"event decay_days", `{"channel_id":"019b6fc0-0000-7000-8000-000000000001","source_ref":"c","events":[{"ref":"e1","content":"x","importance":0.6,"source_trust":1,"source":"s","decay_days":7}]}`, apperr.CodeInvalidRequestBody, "event", intPtr(0), "events[0].decay_days"},
		{"event tier", `{"channel_id":"019b6fc0-0000-7000-8000-000000000001","source_ref":"c","events":[{"ref":"e1","content":"x","importance":0.6,"source_trust":1,"source":"s","tier":"long"}]}`, apperr.CodeInvalidRequestBody, "event", intPtr(0), "events[0].tier"},
		{"event source_ref", `{"channel_id":"019b6fc0-0000-7000-8000-000000000001","source_ref":"c","events":[{"ref":"e1","content":"x","importance":0.6,"source_trust":1,"source":"s","source_ref":"x"}]}`, apperr.CodeInvalidRequestBody, "event", intPtr(0), "events[0].source_ref"},
		{"event importance_level", `{"channel_id":"019b6fc0-0000-7000-8000-000000000001","source_ref":"c","events":[{"ref":"e1","content":"x","importance_level":"normal","source_trust":1,"source":"s"}]}`, apperr.CodeInvalidRequestBody, "event", intPtr(0), "events[0].importance_level"},
		{"rule status", `{"channel_id":"019b6fc0-0000-7000-8000-000000000001","source_ref":"c","rules":[{"ref":"r1","content":"x","importance":0.6,"source_trust":1,"source":"s","status":"active"}]}`, apperr.CodeInvalidRequestBody, "rule", intPtr(0), "rules[0].status"},
		{"link importance", `{"channel_id":"019b6fc0-0000-7000-8000-000000000001","source_ref":"c","links":[{"from":{"memory_id":"019b6fc0-0000-7000-8000-000000000011"},"to":{"memory_id":"019b6fc0-0000-7000-8000-000000000012"},"category":"related","description":"d","source":"s","importance":0.8}]}`, apperr.CodeInvalidRequestBody, "link", intPtr(0), "links[0].importance"},
		{"link nested endpoint unknown field", `{"channel_id":"019b6fc0-0000-7000-8000-000000000001","source_ref":"c","links":[{"from":{"memory_id":"019b6fc0-0000-7000-8000-000000000011"},"to":{"memory_id":"019b6fc0-0000-7000-8000-000000000012"},"category":"related","description":"d","source":"s"},{"from":{"memory_id":"019b6fc0-0000-7000-8000-000000000011"},"to":{"memory_id":"019b6fc0-0000-7000-8000-000000000012","foo":1},"category":"related","description":"d","source":"s"}]}`, apperr.CodeInvalidRequestBody, "link", intPtr(1), "links[1].to.foo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeRecordCreateRequest(strings.NewReader(tc.body))
			if err == nil {
				t.Fatalf("expected decode error")
			}
			code, _, details, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
			failure, ok := details.(*CreateError)
			if code != tc.wantCode || !ok || failure.Stage != "decode" || failure.Outcome != "not_applied" || len(failure.Issues) == 0 {
				t.Fatalf("code=%d, details=%+v, err=%v", code, details, err)
			}
			issue := failure.Issues[0]
			if issue.ObjectType != tc.wantType || issue.Path != tc.wantPath || (tc.wantIdx == nil) != (issue.Index == nil) || (tc.wantIdx != nil && *tc.wantIdx != *issue.Index) {
				t.Fatalf("issue = %+v, want (%s, %v, %s)", issue, tc.wantType, tc.wantIdx, tc.wantPath)
			}
		})
	}
}

func TestRecordCreateRequestPrepareValidation(t *testing.T) {
	decayFn := func(kind, tier string) *float32 {
		if kind == "event" {
			v := float32(14)
			return &v
		}
		return nil
	}
	chID := "019b6fc0-0000-7000-8000-000000000001"

	t.Run("explicit null group and empty request and over limit", func(t *testing.T) {
		req := RecordCreateRequest{ChannelID: chID, SourceRef: "c", Events: json.RawMessage("null")}
		_, err := req.Prepare(decayFn)
		assertRecordCreateIssue(t, err, "record", "events")

		emptyReq := RecordCreateRequest{ChannelID: chID, SourceRef: "c"}
		_, err = emptyReq.Prepare(decayFn)
		assertRecordCreateIssue(t, err, "record", "")

		items := make([]string, 101)
		for i := range items {
			items[i] = fmt.Sprintf(`{"ref":"e%d","content":"c","importance":0.6,"source_trust":1,"source":"s"}`, i)
		}
		overMem := RecordCreateRequest{ChannelID: chID, SourceRef: "c", Events: json.RawMessage("[" + strings.Join(items, ",") + "]")}
		_, err = overMem.Prepare(decayFn)
		assertRecordCreateIssue(t, err, "record", "")

		linkItems := make([]string, 101)
		for i := range linkItems {
			linkItems[i] = fmt.Sprintf(`{"from":{"memory_id":"019b6fc0-0000-7000-8000-000000000011"},"to":{"memory_id":"019b6fc0-0000-7000-8000-%012d"},"category":"related","description":"d","source":"s"}`, i+1)
		}
		overLinks := RecordCreateRequest{ChannelID: chID, SourceRef: "c", Links: json.RawMessage("[" + strings.Join(linkItems, ",") + "]")}
		_, err = overLinks.Prepare(decayFn)
		assertRecordCreateIssue(t, err, "record", "links")
	})

	t.Run("cross-group duplicate ref and entity mutual exclusion", func(t *testing.T) {
		req := RecordCreateRequest{
			ChannelID: chID,
			SourceRef: "c",
			Events:    json.RawMessage(`[{"ref":"dup","content":"e","importance":0.6,"source_trust":1,"source":"s"}]`),
			Rules:     json.RawMessage(`[{"ref":"dup","content":"r","importance":0.8,"source_trust":1,"source":"s"}]`),
			Entities:  json.RawMessage(`[{"node_type":"entity","ref":"ent","entity_type":"person","name":"张三","attr_value":null,"tier":"long","importance":0.6,"source_trust":1,"source":"s"}]`),
		}
		_, err := req.Prepare(decayFn)
		var failure *CreateError
		if !errors.As(err, &failure) || !errors.Is(failure.Cause, gorm.ErrInvalidData) {
			t.Fatalf("expected validate CreateError, got %v", err)
		}
		if len(failure.Issues) < 2 {
			t.Fatalf("expected ref + attr_value issues, got %+v", failure.Issues)
		}
		if failure.Issues[0].ObjectType != "rule" || failure.Issues[0].Path != "rules[0].ref" {
			t.Fatalf("issue[0] = %+v", failure.Issues[0])
		}
		if failure.Issues[1].ObjectType != "entity" || failure.Issues[1].Path != "entities[0].attr_value" {
			t.Fatalf("issue[1] = %+v", failure.Issues[1])
		}

		// 实体/属性互斥字段显式传 null 同样必须拒绝。
		explicitNullMut := `{"channel_id":"` + chID + `","source_ref":"c","entities":[{"node_type":"entity","ref":"e1","entity_type":"person","name":"张三","attr_key":null,"tier":"long","importance":0.6,"source_trust":1,"source":"s"},{"node_type":"attribute","ref":"a1","entity_type":null,"name":null,"attr_key":"role","attr_value":"ops","tier":"mid","importance":0.6,"source_trust":1,"source":"s"}]}`
		mutReq, mutDecErr := DecodeRecordCreateRequest(strings.NewReader(explicitNullMut))
		if mutDecErr != nil {
			t.Fatal(mutDecErr)
		}
		_, err = mutReq.Prepare(decayFn)
		var mutFail *CreateError
		if !errors.As(err, &mutFail) || len(mutFail.Issues) != 3 ||
			mutFail.Issues[0].Path != "entities[0].attr_key" ||
			mutFail.Issues[1].Path != "entities[1].entity_type" ||
			mutFail.Issues[2].Path != "entities[1].name" {
			t.Fatalf("explicit null mutual exclusion issues = %+v, err=%v", mutFail, err)
		}
	})

	t.Run("mixed valid with backward ref and pure links", func(t *testing.T) {
		body := `{
			"channel_id":"019b6fc0-0000-7000-8000-000000000001",
			"source_ref":" conv-42 ",
			"events":[{"ref":"evt1","content":"部署失败","importance":0.8,"source_trust":0.85,"source":"task"}],
			"rules":[{"ref":"rule1","content":"先备份","condition":"  ","importance":0.8,"source_trust":1,"source":"user"}],
			"entities":[
				{"ref":"ent1","node_type":"entity","entity_type":"person","name":"Alice","tier":"long","importance":0.6,"source_trust":1,"source":"user"},
				{"ref":"attr1","node_type":"attribute","attr_key":"role","attr_value":null,"tier":"mid","importance":0.6,"source_trust":1,"source":"user"}
			],
			"links":[
				{"from":{"ref":"ent1"},"to":{"ref":"attr1"},"category":"attribute","description":"角色","source":"user"},
				{"from":{"ref":"rule1"},"to":{"ref":"evt1"},"category":"related","description":"依据","source":"user"}
			]
		}`
		req, err := DecodeRecordCreateRequest(strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		prepared, err := req.Prepare(decayFn)
		if err != nil {
			t.Fatalf("Prepare failed: %+v", err)
		}
		if prepared.SourceRef != "conv-42" || len(prepared.Events) != 1 || len(prepared.Rules) != 1 || len(prepared.Entities) != 2 || len(prepared.Links) != 2 {
			t.Fatalf("prepared = %+v", prepared)
		}
		if prepared.Events[0].Memory.Tier != "short" || prepared.Events[0].Memory.DecayDays == nil || *prepared.Events[0].Memory.DecayDays != 14 {
			t.Fatalf("event policy = %+v", prepared.Events[0].Memory)
		}
		if prepared.Rules[0].Memory.Tier != "long" || prepared.Rules[0].Detail.Condition != nil || prepared.Rules[0].Memory.SourceRef == nil || *prepared.Rules[0].Memory.SourceRef != "conv-42" {
			t.Fatalf("rule policy = %+v", prepared.Rules[0])
		}
		if string(prepared.Entities[1].Detail.AttrValue) != "null" {
			t.Fatalf("attr_value = %q", prepared.Entities[1].Detail.AttrValue)
		}

		pureLinksReq := RecordCreateRequest{
			ChannelID: chID,
			SourceRef: "conv-43",
			Links:     json.RawMessage(`[{"from":{"memory_id":"019b6fc0-0000-7000-8000-000000000011"},"to":{"memory_id":"019b6fc0-0000-7000-8000-000000000012"},"category":"related","description":"d","source":"s"}]`),
		}
		purePrepared, err := pureLinksReq.Prepare(decayFn)
		if err != nil || len(purePrepared.Links) != 1 {
			t.Fatalf("pure links failed: %+v, err=%v", purePrepared, err)
		}
	})
}

func assertRecordCreateIssue(t *testing.T, err error, objectType, path string) {
	t.Helper()
	var failure *CreateError
	if !errors.As(err, &failure) || failure.Stage != "validate" || failure.Outcome != "not_applied" || len(failure.Issues) == 0 {
		t.Fatalf("expected CreateError, got %v", err)
	}
	if failure.Issues[0].ObjectType != objectType || failure.Issues[0].Path != path {
		t.Fatalf("issue = %+v, want (%s, %s)", failure.Issues[0], objectType, path)
	}
}

func intPtr(v int) *int { return &v }
