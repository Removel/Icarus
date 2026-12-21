package dto

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestRuleCreateRequestModels(t *testing.T) {
	var request RuleCreateRequest
	if err := json.Unmarshal([]byte(`{"content":"汇报时先给结论","condition":"  ","importance":0,"source_trust":1,"source":"conversation","decay_days":null}`), &request); err != nil {
		t.Fatal(err)
	}
	metadata, detail, err := request.Models()
	if err != nil || metadata.Kind != "rule" || metadata.Tier != "long" || metadata.Status != "active" || metadata.Importance != 0 || metadata.DecayDays != nil || detail.Condition != nil {
		t.Fatalf("规则默认策略、零值或空白条件不正确: %+v %+v %v", metadata, detail, err)
	}
	request.DecayDays = nil
	_, _, err = request.Models()
	var failure *CreateError
	if !errors.As(err, &failure) || failure.Outcome != "not_applied" || len(failure.Issues) != 1 || failure.Issues[0].ObjectType != "rule" || failure.Issues[0].Path != "decay_days" {
		t.Fatalf("必须定位规则的漏传参数: %#v", err)
	}
}
