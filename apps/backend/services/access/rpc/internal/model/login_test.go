package model

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Removel/Icarus/apps/backend/common"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
)

func newTestLogins(t *testing.T) (*miniredis.Miniredis, *LoginModel) {
	t.Helper()
	r := miniredis.RunT(t)
	client := common.NewRedis(common.RedisConfig{Addr: r.Addr()})
	t.Cleanup(func() { client.Close() })
	return r, NewLoginModel(client)
}

func TestRevokeLogin(t *testing.T) {
	r, logins := newTestLogins(t)
	ctx, device := t.Context(), uuid.NewString()
	if err := logins.SetLogin(ctx, device, "key"); err != nil {
		t.Fatal(err)
	}
	if err := logins.RevokeLogin(ctx, strings.ToUpper(device)); err != nil {
		t.Fatal(err)
	}
	if r.Exists("auth:login:" + device) {
		t.Fatal("未清除相同 UUID 的登录态")
	}
	r.SetError("ERR unavailable")
	if err := logins.RevokeLogin(ctx, device); err == nil {
		t.Fatal("Redis 故障不应返回成功")
	}
}

func TestListLogins(t *testing.T) {
	r, logins := newTestLogins(t)
	ctx := t.Context()
	if err := logins.SetLogin(ctx, uuid.NewString(), "expired"); err != nil {
		t.Fatal(err)
	}
	r.FastForward(30 * 24 * time.Hour)
	if err := r.Set("devicemanage:pair:unused", "1"); err != nil {
		t.Fatal(err)
	}
	if rows, err := logins.ListLogins(ctx); err != nil || len(rows) != 0 {
		t.Fatalf("过期登录态和配对密钥不应出现在列表中：%v %v", rows, err)
	}
	want := make(map[string]bool)
	for range 120 {
		id := uuid.NewString()
		if err := logins.SetLogin(ctx, id, "key"); err != nil {
			t.Fatal(err)
		}
		want[id] = true
	}
	rows, err := logins.ListLogins(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if !want[row] {
			t.Fatalf("出现重复或意外的设备：%s", row)
		}
		delete(want, row)
	}
	if len(want) != 0 {
		t.Fatalf("未读取全部 SCAN 结果，缺少 %d 条", len(want))
	}
	r.SetError("ERR unavailable")
	if rows, err := logins.ListLogins(ctx); err == nil || len(rows) != 0 {
		t.Fatal("读取失败不得返回部分结果或空列表成功")
	}
}

func TestListLoginsOnlyUsersAndPreservesTTL(t *testing.T) {
	r, logins := newTestLogins(t)
	ctx := t.Context()
	first := "10000000-0000-4000-8000-000000000001"
	last := "f0000000-0000-4000-8000-000000000002"
	for _, id := range []string{last, first} {
		if err := logins.SetLogin(ctx, id, "key"); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Set("auth:agent:v2:"+first, "agent-key"); err != nil {
		t.Fatal(err)
	}
	r.FastForward(24 * 24 * time.Hour)
	for _, key := range []string{"auth:legacy:" + first, "auth:agent:not-a-uuid", "auth:login:" + strings.ToUpper(last)} {
		if err := r.Set(key, "unused"); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := logins.ListLogins(ctx)
	want := []string{first, last}
	if err != nil || !slices.Equal(rows, want) {
		t.Fatalf("登录列表 = %v，错误 = %v", rows, err)
	}
	if r.TTL("auth:login:"+first) != 6*24*time.Hour {
		t.Fatal("查询列表不应续期")
	}
}

func TestCheckLoginAndRenew(t *testing.T) {
	r, logins := newTestLogins(t)
	ctx, device := t.Context(), uuid.NewString()
	key := "auth:login:" + device
	check := func(credential string, want bool, ttl time.Duration) {
		t.Helper()
		valid, err := logins.CheckLogin(ctx, device, credential)
		if err != nil || valid != want || r.TTL(key) != ttl {
			t.Fatalf("有效=%t，TTL=%s，错误=%v", valid, r.TTL(key), err)
		}
	}
	if err := logins.SetLogin(ctx, device, "old"); err != nil {
		t.Fatal(err)
	}
	r.FastForward(22 * 24 * time.Hour)
	check("old", true, 8*24*time.Hour)
	if err := logins.SetLogin(ctx, device, "current"); err != nil {
		t.Fatal(err)
	}
	r.FastForward(23 * 24 * time.Hour)
	check("old", false, 7*24*time.Hour)
	check("current", true, 30*24*time.Hour)
	r.FastForward(30 * 24 * time.Hour)
	if valid, err := logins.CheckLogin(ctx, device, "current"); err != common.ErrLoginExpired || valid {
		t.Fatalf("应识别登录态过期，实际 %t %v", valid, err)
	}
	if r.Exists(key) {
		t.Fatal("不能重建已过期的登录态")
	}
}

func TestSetLoginReplacesOnlyCurrentDevice(t *testing.T) {
	r, logins := newTestLogins(t)
	first, second := uuid.NewString(), uuid.NewString()
	set := func(deviceID, key string) {
		t.Helper()
		if err := logins.SetLogin(t.Context(), deviceID, key); err != nil {
			t.Fatal(err)
		}
	}
	set(first, "old")
	set(second, "other")
	r.FastForward(time.Hour)
	set(strings.ToUpper(first), "new")

	if len(r.Keys()) != 2 {
		t.Fatal("每台设备只应保留一个登录态")
	}
	for _, tc := range []struct {
		device, value string
		ttl           time.Duration
	}{
		{first, "new", 30 * 24 * time.Hour},
		{second, "other", 30*24*time.Hour - time.Hour},
	} {
		key := "auth:login:" + tc.device
		if value, err := r.Get(key); err != nil || value != tc.value || r.TTL(key) != tc.ttl {
			t.Fatalf("%s 的值或有效期不符合预期", key)
		}
	}
}

func TestIgnoreAgentLogin(t *testing.T) {
	r, m := newTestLogins(t)
	id := uuid.NewString()
	if err := r.Set("auth:agent:v2:"+id, "old"); err != nil {
		t.Fatal(err)
	}
	if valid, err := m.CheckLogin(t.Context(), id, "old"); err != common.ErrLoginExpired || valid {
		t.Fatal("旧 Agent 登录态不应通过认证")
	}
}
