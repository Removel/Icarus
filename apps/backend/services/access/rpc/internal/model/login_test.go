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
	if err := logins.RevokeLogin(ctx, "unknown", device); err == nil {
		t.Fatal("不应接受未知身份")
	}
	if !r.Exists("auth:login:" + device) {
		t.Fatal("无效目标不应修改登录态")
	}
	if err := logins.RevokeLogin(ctx, "user", strings.ToUpper(device)); err != nil {
		t.Fatal(err)
	}
	if r.Exists("auth:login:" + device) {
		t.Fatal("未清除相同 UUID 的登录态")
	}
	r.SetError("ERR unavailable")
	if err := logins.RevokeLogin(ctx, "user", device); err == nil {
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
	if err := logins.SetPairKey(ctx, "unused"); err != nil {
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
		if row.IdentityType != "user" || !want[row.DeviceID] {
			t.Fatalf("出现重复或意外的设备：%s", row.DeviceID)
		}
		delete(want, row.DeviceID)
	}
	if len(want) != 0 {
		t.Fatalf("未读取全部 SCAN 结果，缺少 %d 条", len(want))
	}
	r.SetError("ERR unavailable")
	if rows, err := logins.ListLogins(ctx); err == nil || len(rows) != 0 {
		t.Fatal("读取失败不得返回部分结果或空列表成功")
	}
}

func TestListLoginsGroupsIdentitiesAndPreservesTTL(t *testing.T) {
	r, logins := newTestLogins(t)
	ctx := t.Context()
	first := "10000000-0000-4000-8000-000000000001"
	last := "f0000000-0000-4000-8000-000000000002"
	for _, id := range []string{last, first} {
		if err := logins.SetLogin(ctx, id, "key"); err != nil {
			t.Fatal(err)
		}
	}
	if err := logins.SetPairKey(ctx, "pair"); err != nil {
		t.Fatal(err)
	}
	if ok, err := logins.PairAgent(ctx, "pair", first, "agent-key"); err != nil || !ok {
		t.Fatalf("配对失败：%v", err)
	}
	r.FastForward(24 * 24 * time.Hour)
	for _, key := range []string{"auth:legacy:" + first, "auth:agent:not-a-uuid", "auth:login:" + strings.ToUpper(last)} {
		if err := r.Set(key, "unused"); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := logins.ListLogins(ctx)
	want := []Login{{"user", first}, {"user", last}, {"agent", first}}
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
	check := func(credential, want string, ttl time.Duration) {
		t.Helper()
		identity, err := logins.CheckLogin(ctx, device, credential)
		if err != nil || identity != want || r.TTL(key) != ttl {
			t.Fatalf("身份=%q，TTL=%s，错误=%v", identity, r.TTL(key), err)
		}
	}
	if err := logins.SetLogin(ctx, device, "old"); err != nil {
		t.Fatal(err)
	}
	r.FastForward(22 * 24 * time.Hour)
	check("old", "user", 8*24*time.Hour)
	if err := logins.SetLogin(ctx, device, "current"); err != nil {
		t.Fatal(err)
	}
	r.FastForward(23 * 24 * time.Hour)
	check("old", "", 7*24*time.Hour)
	check("current", "user", 30*24*time.Hour)
	r.FastForward(30 * 24 * time.Hour)
	check("current", "", 0)
	if r.Exists(key) {
		t.Fatal("不能重建已过期的登录态")
	}
}

func TestPairKeyCanOnlyBeConsumedOnce(t *testing.T) {
	r, logins := newTestLogins(t)
	ctx := t.Context()
	if err := logins.SetPairKey(ctx, "one-time"); err != nil {
		t.Fatal(err)
	}
	if r.TTL("auth:pair:one-time") != 5*time.Minute {
		t.Fatal("配对密钥有效期应为 5 分钟")
	}
	type result struct {
		id  string
		ok  bool
		err error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for range 2 {
		go func() {
			id := uuid.NewString()
			<-start
			ok, err := logins.PairAgent(ctx, "one-time", strings.ToUpper(id), "agent-key")
			results <- result{id, ok, err}
		}()
	}
	close(start)
	wins := 0
	for range 2 {
		res := <-results
		if res.err != nil {
			t.Fatal(res.err)
		}
		if res.ok {
			wins++
		}
		if r.Exists("auth:agent:"+res.id) != res.ok {
			t.Fatal("登录态与配对结果不一致")
		}
	}
	if r.Exists("auth:pair:one-time") {
		t.Fatal("成功配对后应删除一次性密钥")
	}
	if wins != 1 || len(r.Keys()) != 1 {
		t.Fatal("并发配对只能建立一个登录态")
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
