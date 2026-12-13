package model

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/Removel/Icarus/apps/backend/common/testutil"

	"github.com/google/uuid"
)

func TestInstancePostgres(t *testing.T) {
	db := testutil.Postgres(t, "../../../../../migrations/00004_agent_instance.sql")
	store := NewStore(db)
	ctx := t.Context()
	id := uuid.NewString()
	read := func() *Instance {
		t.Helper()
		i, err := store.Get(ctx, id)
		if err != nil || i == nil {
			t.Fatalf("读取实例失败：%v", err)
		}
		return i
	}

	created := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	i := Instance{
		DeviceID: id, Name: "首次登记", Endpoint: "http://first",
		Enabled: true, CreatedAt: created, AgentKeyHash: bytes.Repeat([]byte{1}, 32),
	}
	if err := store.UpsertInstance(ctx, i); err != nil {
		t.Fatal(err)
	}
	if !read().Enabled {
		t.Fatal("首次登记应启用")
	}
	if err := store.Enable(ctx, id, false); err != nil {
		t.Fatal(err)
	}

	// 重配传入新的密钥和默认启用状态，只有资料和摘要应更新。
	i.Name, i.Endpoint = "重配", "http://second"
	i.CreatedAt = created.Add(time.Hour)
	i.AgentKeyHash = bytes.Repeat([]byte{2}, 32)
	if err := store.UpsertInstance(ctx, i); err != nil {
		t.Fatal(err)
	}
	got := read()
	if got.Enabled || !got.CreatedAt.Equal(created) || got.Name != i.Name || got.Endpoint != i.Endpoint || !bytes.Equal(got.AgentKeyHash, i.AgentKeyHash) {
		t.Fatal("重配应保留禁用状态和创建时间，并更新资料与凭据摘要")
	}

	edit := Instance{DeviceID: id, Name: "改名", Endpoint: "http://third", Enabled: true}
	if err := store.Update(ctx, edit); err != nil {
		t.Fatal(err)
	}
	got = read()
	if got.Name != edit.Name || got.Endpoint != edit.Endpoint || got.Enabled || !bytes.Equal(got.AgentKeyHash, i.AgentKeyHash) {
		t.Fatal("修改资料不得更改密钥摘要或启用状态")
	}
	for range 2 {
		if err := store.Delete(ctx, id); err != nil {
			t.Fatalf("删除应幂等：%v", err)
		}
	}
	if _, err := store.Get(ctx, id); !errors.Is(err, ErrInstanceNotFound) {
		t.Fatalf("查询已删除的实例：%v", err)
	}
	if err := store.Update(ctx, edit); !errors.Is(err, ErrInstanceNotFound) {
		t.Fatalf("修改已删除的实例：%v", err)
	}
}
