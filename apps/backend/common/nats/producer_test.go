package nats

import (
	"context"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"
)

func TestPublishRequiresStreamAck(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	url := testServer(t)
	open := func(name, subject string) *Client {
		t.Helper()
		c, err := Open(ctx, url, jetstream.StreamConfig{Name: name, Subjects: []string{subject}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.Close)
		return c
	}
	client := open("FIRST", "first.in")
	open("SECOND", "second.in")
	if _, err := client.Publish(ctx, "second.in", "wrong-stream", []byte("message")); err == nil {
		t.Fatal("其他 Stream 的确认不能视为发布成功")
	}
	client.Close()
	if _, err := client.Publish(ctx, "first.in", "closed", nil); err == nil {
		t.Fatal("连接关闭后不得误报发布成功")
	}
}
