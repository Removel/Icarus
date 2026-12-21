package common

import (
	"testing"

	"github.com/alicebob/miniredis/v2"
)

func TestOpenRedis(t *testing.T) {
	r := miniredis.RunT(t)
	r.RequireAuth("test-password")
	client := OpenRedis(r.Addr(), "test-password")
	t.Cleanup(func() { client.Close() })
	if err := client.Ping(t.Context()).Err(); err != nil {
		t.Fatalf("Redis 连接或认证失败：%v", err)
	}
}
