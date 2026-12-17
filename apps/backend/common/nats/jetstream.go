// Package nats 为后端服务提供基于 JetStream 的同步发布和手动确认消费。
package nats

import (
	"context"
	"fmt"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// Client 持有连接及调用方指定的 Stream，可供生产和消费共用。
type Client struct {
	conn   *nats.Conn
	js     jetstream.JetStream
	stream jetstream.Stream
}

// Open 按服务提供的配置创建或更新 Stream，不预设主题和保留策略。
func Open(ctx context.Context, url string, cfg jetstream.StreamConfig, opts ...nats.Option) (*Client, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	conn, err := nats.Connect(url, opts...)
	if err != nil {
		return nil, fmt.Errorf("连接 NATS：%w", err)
	}
	js, err := jetstream.New(conn)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("初始化 JetStream：%w", err)
	}
	stream, err := js.CreateOrUpdateStream(ctx, cfg)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("初始化 Stream %q：%w", cfg.Name, err)
	}
	return &Client{conn: conn, js: js, stream: stream}, nil
}

// Close 应在停止消费和完成消息确认后调用。
func (c *Client) Close() {
	c.conn.Close()
}
