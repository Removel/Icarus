package link

import (
	"encoding/json"
	"testing"
)

func TestLinkUpdateRequestFields(t *testing.T) {
	fields, err := (LinkUpdateRequest{SourceRef: json.RawMessage(`null`)}).Fields()
	if err != nil || len(fields) != 1 || fields["source_ref"] != nil {
		t.Fatalf("显式 NULL 丢失: %+v %v", fields, err)
	}
	fields, err = (LinkUpdateRequest{SourceRef: json.RawMessage(`""`)}).Fields()
	if err != nil || fields["source_ref"] != "" {
		t.Fatalf("空字符串丢失: %+v %v", fields, err)
	}
}
