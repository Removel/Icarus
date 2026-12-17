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

func TestDecodeRecordKnowledgeRequestStrict(t *testing.T) {
	for _, tc := range []struct {
		name     string
		body     string
		wantCode int
		wantType string
		wantIdx  *int
		wantPath string
	}{
		{"empty body", "", apperr.CodeMissingArgument, "knowledge", nil, "metadata"},
		{"invalid json", "{", apperr.CodeInvalidRequestBody, "knowledge", nil, "metadata"},
		{"unknown item field tier", `{"channel_id":"019b6fc0-0000-7000-8000-000000000001","source_ref":"c","items":[{"ref":"k1","file_field":"f0","title":"t","description":"d","importance":0.8,"source_trust":0.7,"source":"s","tier":"long"}]}`, apperr.CodeInvalidRequestBody, "knowledge", intPtr(0), "metadata.items[0].tier"},
		{"unknown item field file_ref", `{"channel_id":"019b6fc0-0000-7000-8000-000000000001","source_ref":"c","items":[{"ref":"k1","file_field":"f0","title":"t","description":"d","importance":0.8,"source_trust":0.7,"source":"s","file_ref":"/tmp/a"}]}`, apperr.CodeInvalidRequestBody, "knowledge", intPtr(0), "metadata.items[0].file_ref"},
		{"unknown item field decay_days", `{"channel_id":"019b6fc0-0000-7000-8000-000000000001","source_ref":"c","items":[{"ref":"k1","file_field":"f0","title":"t","description":"d","importance":0.8,"source_trust":0.7,"source":"s","decay_days":90}]}`, apperr.CodeInvalidRequestBody, "knowledge", intPtr(0), "metadata.items[0].decay_days"},
		{"unknown item field embedding", `{"channel_id":"019b6fc0-0000-7000-8000-000000000001","source_ref":"c","items":[{"ref":"k1","file_field":"f0","title":"t","description":"d","importance":0.8,"source_trust":0.7,"source":"s","embedding":[0.1]}]}`, apperr.CodeInvalidRequestBody, "knowledge", intPtr(0), "metadata.items[0].embedding"},
		{"unknown link field", `{"channel_id":"019b6fc0-0000-7000-8000-000000000001","source_ref":"c","items":[{"ref":"k1","file_field":"f0","title":"t","description":"d","importance":0.8,"source_trust":0.7,"source":"s"}],"links":[{"from":{"ref":"k1"},"to":{"memory_id":"019b6fc0-0000-7000-8000-000000000011"},"category":"related","description":"d","source":"s","extra":1}]}`, apperr.CodeInvalidRequestBody, "link", intPtr(0), "metadata.links[0].extra"},
		{"unknown nested endpoint field", `{"channel_id":"019b6fc0-0000-7000-8000-000000000001","source_ref":"c","items":[{"ref":"k1","file_field":"f0","title":"t","description":"d","importance":0.8,"source_trust":0.7,"source":"s"}],"links":[{"from":{"ref":"k1","foo":1},"to":{"memory_id":"019b6fc0-0000-7000-8000-000000000011"},"category":"related","description":"d","source":"s"}]}`, apperr.CodeInvalidRequestBody, "link", intPtr(0), "metadata.links[0].from.foo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeRecordKnowledgeRequest([]byte(tc.body))
			if err == nil {
				t.Fatal("expected decode error")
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

func TestRecordKnowledgeRequestPrepareValidation(t *testing.T) {
	decayFn := func(kind, tier string) *float32 {
		v := float32(90)
		return &v
	}
	chID := "019b6fc0-0000-7000-8000-000000000001"

	t.Run("items count null and over 20", func(t *testing.T) {
		for _, itemsRaw := range []json.RawMessage{nil, json.RawMessage("[]"), json.RawMessage("null")} {
			req := RecordKnowledgeRequest{ChannelID: chID, SourceRef: "c", Items: itemsRaw}
			_, err := req.Prepare(decayFn)
			var failure *CreateError
			if !errors.As(err, &failure) || failure.Issues[0].Path != "metadata.items" {
				t.Fatalf("items=%s -> err=%v", itemsRaw, err)
			}
		}

		many := make([]string, 21)
		for i := range many {
			many[i] = fmt.Sprintf(`{"ref":"k%d","file_field":"f%d","title":"t","description":"d","importance":0.8,"source_trust":0.7,"source":"s"}`, i, i)
		}
		req := RecordKnowledgeRequest{ChannelID: chID, SourceRef: "c", Items: json.RawMessage("[" + strings.Join(many, ",") + "]")}
		_, err := req.Prepare(decayFn)
		var failure *CreateError
		if !errors.As(err, &failure) || failure.Issues[0].Path != "metadata.items" {
			t.Fatalf("over 20 items -> err=%v", err)
		}
	})

	t.Run("file_field validation and duplicate document_path", func(t *testing.T) {
		req := RecordKnowledgeRequest{
			ChannelID: chID,
			SourceRef: "c",
			Items: json.RawMessage(`[
				{"ref":"k1","file_field":"metadata","title":"t1","description":"d1","importance":0.8,"source_trust":0.7,"source":"s","document_path":"guides/a.md"},
				{"ref":"k2","file_field":"f0","title":"t2","description":"d2","importance":0.8,"source_trust":0.7,"source":"s","document_path":"./guides/a.md"},
				{"ref":"k3","file_field":"f0","title":"t3","description":"d3","importance":0.8,"source_trust":0.7,"source":"s","document_path":"../bad.md"}
			]`),
		}
		_, err := req.Prepare(decayFn)
		var failure *CreateError
		if !errors.As(err, &failure) || !errors.Is(failure.Cause, gorm.ErrInvalidData) {
			t.Fatalf("expected validate error, got %v", err)
		}
		if len(failure.Issues) < 3 {
			t.Fatalf("expected file_field & path issues, got %+v", failure.Issues)
		}

		dupPathOnly := RecordKnowledgeRequest{
			ChannelID: chID,
			SourceRef: "c",
			Items: json.RawMessage(`[
				{"ref":"k1","file_field":"f0","title":"t1","description":"d1","importance":0.8,"source_trust":0.7,"source":"s","document_path":"guides/a.md"},
				{"ref":"k2","file_field":"f1","title":"t2","description":"d2","importance":0.8,"source_trust":0.7,"source":"s","document_path":"./guides/a.md"}
			]`),
		}
		_, err = dupPathOnly.Prepare(decayFn)
		code, _, details, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
		dupFail := details.(*CreateError)
		if code != apperr.CodeResourceConflict || dupFail.Issues[0].Path != "metadata.items[1].document_path" {
			t.Fatalf("dup doc path code=%d, details=%+v", code, dupFail)
		}
	})

	t.Run("links restrictions and valid batch", func(t *testing.T) {
		badLinks := RecordKnowledgeRequest{
			ChannelID: chID,
			SourceRef: "c",
			Items:     json.RawMessage(`[{"ref":"k1","file_field":"f0","title":"t","description":"d","importance":0.8,"source_trust":0.7,"source":"s"}]`),
			Links: json.RawMessage(`[
				{"from":{"memory_id":"019b6fc0-0000-7000-8000-000000000011"},"to":{"memory_id":"019b6fc0-0000-7000-8000-000000000012"},"category":"related","description":"d","source":"s"},
				{"from":{"ref":"k1"},"to":{"memory_id":"019b6fc0-0000-7000-8000-000000000011"},"category":"attribute","description":"d","source":"s"}
			]`),
		}
		_, err := badLinks.Prepare(decayFn)
		var failure *CreateError
		if !errors.As(err, &failure) || len(failure.Issues) != 2 {
			t.Fatalf("bad knowledge links = %+v", err)
		}

		validBody := `{
			"channel_id":"019b6fc0-0000-7000-8000-000000000001",
			"source_ref":"conv-42",
			"items":[
				{"ref":"k1","file_field":"f0","title":" 指南 ","description":" 说明 ","tags":[" db ","db"],"importance":0.8,"source_trust":0.7,"source":"model_inference"},
				{"ref":"k2","file_field":"f1","title":"清单","description":"步骤","importance":0.8,"source_trust":0.7,"source":"model_inference"}
			],
			"links":[
				{"from":{"ref":"k2"},"to":{"ref":"k1"},"category":"related","description":"配套","source":"model_inference"},
				{"from":{"ref":"k1"},"to":{"memory_id":"019b6fc0-0000-7000-8000-000000000012"},"category":"related","description":"关联","source":"model_inference"}
			]
		}`
		req, err := DecodeRecordKnowledgeRequest([]byte(validBody))
		if err != nil {
			t.Fatal(err)
		}
		prepared, err := req.Prepare(decayFn)
		if err != nil {
			t.Fatalf("valid Prepare failed: %+v", err)
		}
		if len(prepared.Items) != 2 || len(prepared.Links) != 2 {
			t.Fatalf("prepared = %+v", prepared)
		}
		if prepared.Items[0].Memory.Tier != "long" || *prepared.Items[0].Memory.DecayDays != 90 || len(prepared.Items[0].Detail.Tags) != 1 || prepared.Items[0].Detail.Tags[0] != "db" {
			t.Fatalf("item[0] = %+v", prepared.Items[0])
		}
	})
}
