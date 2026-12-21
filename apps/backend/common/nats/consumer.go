package nats

import (
	"context"
	"fmt"

	"github.com/nats-io/nats.go/jetstream"
)

// Consume 逐条拉取，交给业务处理函数显式调用 Ack、DoubleAck 或 NakWithDelay。
// 返回 nil 表示继续拉取，不代表确认消息；处理函数返回错误或上下文取消时停止。
func (c *Client) Consume(ctx context.Context, cfg jetstream.ConsumerConfig, handle func(jetstream.Msg) error) error {
	cfg.AckPolicy = jetstream.AckExplicitPolicy
	consumer, err := c.stream.CreateOrUpdateConsumer(ctx, cfg)
	if err != nil {
		return fmt.Errorf("初始化 JetStream 消费者：%w", err)
	}
	messages, err := consumer.Messages(jetstream.PullMaxMessages(1))
	if err != nil {
		return fmt.Errorf("订阅 JetStream 消息：%w", err)
	}
	defer messages.Stop()
	for ctx.Err() == nil {
		msg, err := messages.Next(jetstream.NextContext(ctx))
		if err != nil {
			return err
		}
		if err := handle(msg); err != nil {
			return err
		}
	}
	return ctx.Err()
}
