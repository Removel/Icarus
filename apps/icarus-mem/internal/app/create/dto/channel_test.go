package dto

import (
	"errors"
	"testing"
)

func TestChannelCreateRequestModel(t *testing.T) {
	item, err := ChannelCreateRequest{Name: " 架构讨论 ", Description: " 系统架构与决策记录 "}.Model()
	if err != nil {
		t.Fatalf("合法请求转换失败: %v", err)
	}
	if item.Name != "架构讨论" || item.Description != "系统架构与决策记录" || item.Status != "active" {
		t.Fatalf("规范化或默认值错误: %+v", item)
	}

	for name, req := range map[string]ChannelCreateRequest{
		"空白名称":   {Name: "   ", Description: "desc"},
		"空白描述":   {Name: "topic", Description: "\t\n"},
		"名称含NUL": {Name: "bad\x00name", Description: "desc"},
		"描述含NUL": {Name: "topic", Description: "bad\x00desc"},
	} {
		_, err := req.Model()
		var failure *CreateError
		if !errors.As(err, &failure) || failure.Stage != "validate" || failure.Outcome != "not_applied" || len(failure.Issues) == 0 {
			t.Fatalf("%s 期望校验失败 CreateError，实际 %#v", name, err)
		}
	}
}
