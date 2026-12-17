package nats

import (
	"context"

	"github.com/nats-io/nats.go/jetstream"
)

// Publish 等待目标 Stream 的发布确认。提供消息 ID 时可在 Stream 去重窗口内去重。
func (c *Client) Publish(ctx context.Context, subject, messageID string, data []byte) (*jetstream.PubAck, error) {
	opts := []jetstream.PublishOpt{jetstream.WithExpectStream(c.stream.CachedInfo().Config.Name)}
	if messageID != "" {
		opts = append(opts, jetstream.WithMsgID(messageID))
	}
	return c.js.Publish(ctx, subject, data, opts...)
}
