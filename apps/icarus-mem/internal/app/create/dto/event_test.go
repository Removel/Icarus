package dto

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestEventCreateRequestModels(t *testing.T) {
	var request EventCreateRequest
	if err := json.Unmarshal([]byte(`{"content":"一次完整事件","importance":0,"source_trust":1,"source":"conversation","decay_days":null}`), &request); err != nil {
		t.Fatal(err)
	}
	metadata, detail, err := request.Models()
	if err != nil || metadata.Kind != "event" || metadata.Tier != "short" || metadata.Status != "active" || metadata.Importance != 0 || metadata.DecayDays != nil || detail.Content != "一次完整事件" {
		t.Fatalf("创建策略或显式零值、null 不正确: %+v %+v %v", metadata, detail, err)
	}
	request.DecayDays = nil
	request.TimeRange = new(string)
	*request.TimeRange = `empty`
	_, _, err = request.Models()
	var failure *EventCreateError
	if !errors.As(err, &failure) || len(failure.Issues) != 2 || failure.Issues[0].Path != "decay_days" || failure.Issues[1].Path != "time_range" {
		t.Fatalf("应在写入前定位漏传和时间错误: %#v", err)
	}
}
