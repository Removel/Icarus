package dto

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestEntityCreateRequestModels(t *testing.T) {
	var request EntityCreateRequest
	if err := json.Unmarshal([]byte(`{"node_type":"entity","entity_type":"person","name":"张三","tier":"long","importance":0,"source_trust":1,"source":"conversation","decay_days":null}`), &request); err != nil {
		t.Fatal(err)
	}
	metadata, detail, err := request.Models()
	if err != nil || metadata.Kind != "entity" || metadata.Tier != "long" || detail.NodeType != "entity" || detail.Name == nil || *detail.Name != "张三" || len(detail.AttrValue) != 0 {
		t.Fatalf("实体字段或元数据不正确: %+v %+v %v", metadata, detail, err)
	}
	request.NodeType, request.EntityType, request.Name = "attribute", nil, nil
	key := "偏好"
	request.AttrKey = &key
	for _, raw := range []string{"0", "false", `""`, "[]", "{}", "null"} {
		request.AttrValue = json.RawMessage(raw)
		metadata, detail, err = request.Models()
		if err != nil || metadata.Kind != "entity" || detail.NodeType != "attribute" || string(detail.AttrValue) != raw || detail.EntityType != nil || detail.Name != nil {
			t.Fatalf("属性值 %s 必须保留而非当作漏传: %+v, %v", raw, detail, err)
		}
	}
	request.AttrValue = nil
	_, _, err = request.Models()
	var failure *CreateError
	if !errors.As(err, &failure) || len(failure.Issues) != 1 || failure.Issues[0].Path != "attr_value" {
		t.Fatalf("属性缺失值应在写入前报错，不能与 JSON null 混淆: %#v", err)
	}
	request.AttrValue = json.RawMessage("null")
	name := "不应混入属性记录的名称"
	request.Name = &name
	_, _, err = request.Models()
	if !errors.As(err, &failure) || len(failure.Issues) != 1 || failure.Issues[0].Path != "name" {
		t.Fatalf("属性不能使用实体名称字段: %#v", err)
	}
}
