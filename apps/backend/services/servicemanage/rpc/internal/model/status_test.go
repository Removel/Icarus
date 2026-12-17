package model

import (
	"testing"
	"time"

	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestStatusLifecycle(t *testing.T) {
	r := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: r.Addr()})
	t.Cleanup(func() { client.Close() })
	ctx := t.Context()
	store := NewStatusStore(client, 90*time.Second)
	caps := []*pb.Capability{{Name: "weather", Description: "天气", Parameters: `{"type":"object"}`}}
	if err := store.Report(ctx, "a", caps); err != nil {
		t.Fatal(err)
	}
	if r.TTL("service:{a}:status") != 90*time.Second {
		t.Fatal("心跳应设置 90 秒过期时间")
	}
	r.FastForward(time.Minute)
	if err := store.Report(ctx, "b", caps); err != nil {
		t.Fatal(err)
	}
	if err := store.Report(ctx, "a", nil); err != nil {
		t.Fatal(err)
	}
	r.FastForward(time.Minute)
	states, err := store.List(ctx, []string{"b", "missing", "a"})
	if err != nil || len(states) != 2 || states["a"].LastHeartbeatAt.IsZero() || len(states["a"].Capabilities) != 0 {
		t.Fatalf("上报空列表应刷新 TTL 并清理旧能力，离线服务不返回：%v", err)
	}
	if got := states["b"].Capabilities; len(got) != 1 || got[0].Name != "weather" || got[0].Parameters != caps[0].Parameters {
		t.Fatal("能力声明未完整保留")
	}
	if err := store.Offline(ctx, "b"); err != nil {
		t.Fatal(err)
	}
	if state, err := store.Get(ctx, "b"); err != nil || state != nil {
		t.Fatalf("主动下线后不再返回状态：%v", err)
	}
	r.FastForward(31 * time.Second)
	if state, err := store.Get(ctx, "a"); err != nil || state != nil {
		t.Fatalf("心跳过期后应离线：%v", err)
	}
	if states, err := store.List(ctx, nil); err != nil || len(states) != 0 {
		t.Fatalf("空列表不应触发无参数的 MGET：%v", err)
	}
	if err := r.Set("service:{a}:status", "invalid"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get(ctx, "a"); err == nil {
		t.Fatal("损坏的状态不能当作离线")
	}
}
