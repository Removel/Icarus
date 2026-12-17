package nats

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"
)

func TestJetStreamDelivery(t *testing.T) {
	url := testServer(t)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	stream := jetstream.StreamConfig{Name: "TEST", Subjects: []string{"test.in"}, Storage: jetstream.FileStorage}
	producer, err := Open(ctx, url, stream)
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()
	ack, err := producer.Publish(ctx, "test.in", "msg-1", []byte("first"))
	if err != nil || ack.Stream != "TEST" || ack.Sequence == 0 || ack.Duplicate {
		t.Fatalf("未收到首次持久化确认：%v", err)
	}
	duplicate, err := producer.Publish(ctx, "test.in", "msg-1", []byte("duplicate"))
	if err != nil || !duplicate.Duplicate || duplicate.Sequence != ack.Sequence {
		t.Fatalf("相同消息 ID 应由 JetStream 去重：%v", err)
	}
	if _, err := producer.Publish(ctx, "test.in", "msg-2", []byte("second")); err != nil {
		t.Fatal(err)
	}
	producer.Close()

	consumer, err := Open(ctx, url, stream)
	if err != nil {
		t.Fatal(err)
	}
	defer consumer.Close()
	cfg := jetstream.ConsumerConfig{Durable: "worker", FilterSubject: "test.in", MaxAckPending: 1, MaxDeliver: 3}
	stop := errors.New("结束本轮消费")
	var count int
	err = consumer.Consume(ctx, cfg, func(msg jetstream.Msg) error {
		count++
		meta, err := msg.Metadata()
		if err != nil {
			return err
		}
		if string(msg.Data()) != "first" || meta.NumDelivered != uint64(count) {
			t.Fatalf("应先重投第一条消息，实际第 %d 次收到 %q", count, msg.Data())
		}
		if count == 1 {
			return msg.NakWithDelay(10 * time.Millisecond)
		}
		if err := msg.DoubleAck(ctx); err != nil {
			return err
		}
		return stop
	})
	if !errors.Is(err, stop) || count != 2 {
		t.Fatalf("消费或重投失败：%v，次数 %d", err, count)
	}
	// 同名持久消费者恢复时应从尚未确认的第二条消息继续。
	err = consumer.Consume(ctx, cfg, func(msg jetstream.Msg) error {
		if string(msg.Data()) != "second" {
			t.Fatalf("已确认消息不应再次投递：%q", msg.Data())
		}
		if err := msg.DoubleAck(ctx); err != nil {
			return err
		}
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("消费应随调用方取消退出：%v", err)
	}
}
