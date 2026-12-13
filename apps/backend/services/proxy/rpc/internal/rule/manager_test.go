package rule

import (
	"context"
	"errors"
	"testing"
)

func TestPublishRules(t *testing.T) {
	ctx := t.Context()
	r := Rule{Action: "mem.get", Target: "mem", Protocol: "http", Method: "GET", Path: "/v1/items/{id}", Enabled: true, AllowUser: true}
	var writes int
	var fail bool
	m, err := New([]string{"mem"}, []Rule{r}, func(_ context.Context, _ Rule, _ bool) error {
		writes++
		if fail {
			return errors.New("写入失败")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	match := func() Rule {
		t.Helper()
		got, ok := m.Match("mem", "GET", "/v1/items/42")
		if !ok {
			t.Fatal("找不到已发布的规则")
		}
		return got
	}
	old := match()
	trailing := Rule{Action: "index", Target: "mem", Method: "GET", Path: "/index/", Enabled: true}
	if err := m.Create(ctx, trailing); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Match("mem", "GET", "/index"); ok {
		t.Fatal("不应将自动重定向当成匹配")
	}
	if err := m.Delete(ctx, trailing.Action); err != nil {
		t.Fatal(err)
	}
	writes = 0
	for _, path := range []string{"/v1/items/42/extra", "/v1/items/", "/v1/items/..", "/v1//items/42"} {
		if _, ok := m.Match("mem", "GET", path); ok {
			t.Fatalf("错误匹配 %s", path)
		}
	}
	for _, bad := range []Rule{
		{Action: "alias", Target: "mem", Protocol: "http", Method: "GET", Path: "/v1/items/{key}"},
		{Action: "bad", Target: "mem", Protocol: "websocket", Method: "POST", Path: "/ws"},
		{Action: "bad", Target: "bad", Protocol: "http", Method: "POST", Path: "/ok"},
	} {
		if err := m.Create(ctx, bad); err == nil {
			t.Fatalf("接受了非法规则：%v", bad)
		}
	}
	if writes != 0 {
		t.Fatal("非法规则不应写入")
	}
	fail = true
	if err := m.SetEnabled(ctx, r.Action, false); err == nil || !match().Enabled {
		t.Fatal("保存失败应保留原快照")
	}
	fail = false
	if err := m.SetEnabled(ctx, r.Action, false); err != nil || match().Enabled || !old.Enabled {
		t.Fatal("快照切换影响了已匹配的请求")
	}
	r.Path = "/v2/items/{id}"
	if err := m.Update(ctx, r); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Match("mem", "GET", "/v1/items/42"); ok {
		t.Fatal("旧路由仍可匹配")
	}
	if _, ok := m.Match("mem", "GET", "/v2/items/42"); !ok {
		t.Fatal("新路由未生效")
	}
	if err := m.Delete(ctx, r.Action); err != nil || len(m.List()) != 0 {
		t.Fatal("删除未生效")
	}
}
