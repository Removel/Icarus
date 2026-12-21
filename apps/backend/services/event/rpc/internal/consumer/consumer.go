package consumer

import (
	"context"
	"errors"
	"sync"
	"time"

	pb "github.com/Removel/Icarus/apps/backend/services/event/rpc/eventpb"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/delivery"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/envelope"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/svc"
	sm "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"github.com/nats-io/nats.go/jetstream"
	"github.com/zeromicro/go-zero/core/logx"
	"google.golang.org/protobuf/encoding/protojson"
)

// Run 随 RPC 进程运行。订阅中断时复用同一持久消费者恢复未确认消息。
func Run(ctx context.Context, c *svc.ServiceContext) {
	q := c.QueueConfig
	var wg sync.WaitGroup
	wg.Go(func() { consume(ctx, c, q.Subject, q.Consumer) })
	wg.Go(func() { consume(ctx, c, q.UrgentSubject, q.UrgentConsumer) })
	wg.Wait()
}

func consume(ctx context.Context, c *svc.ServiceContext, subject, name string) {
	q := c.QueueConfig
	cfg := jetstream.ConsumerConfig{
		Durable: name, FilterSubject: subject, AckWait: 30 * time.Second,
		// 由投递逻辑决定何时终止，不能让数据库故障导致消息在记录终态前停止重投。
		MaxDeliver: -1,
	}
	for ctx.Err() == nil {
		err := c.Queue.Consume(ctx, cfg, func(msg jetstream.Msg) error {
			return handle(ctx, c, msg)
		})
		if ctx.Err() != nil {
			return
		}
		logx.Errorf("事件消费中断，等待恢复：%v", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(q.RetryDelay):
		}
	}
}

func handle(ctx context.Context, c *svc.ServiceContext, msg jetstream.Msg) error {
	var event pb.IncomingEvent
	if err := protojson.Unmarshal(msg.Data(), &event); err != nil || envelope.Validate(&event) != nil {
		logx.Error("事件队列消息格式无效，终止重投")
		return msg.Term()
	}
	meta, err := msg.Metadata()
	if err != nil {
		return err
	}
	id := event.EventId
	// 限制单次处理时间，给消息确认留出余量。
	attempt, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	created, err := c.Events.Create(attempt, &event)
	if err != nil {
		return retryStorage(c, msg, id, err)
	}
	if !created {
		row, err := c.Events.Get(attempt, id)
		if err != nil {
			return retryStorage(c, msg, id, err)
		}
		if row.DeliveryStatus != model.DeliveryPending {
			return msg.DoubleAck(attempt)
		}
		// 上一次 HTTP 已受理，仍未收到任务关联或失败回报。给最后一次投递留出完整回报窗口。
		if event.Kind == "chat" && row.TargetServiceID != nil && meta.NumDelivered > uint64(c.QueueConfig.MaxAttempts) {
			if err := c.Events.MarkDeliveryFailed(attempt, id); err != nil {
				return retryStorage(c, msg, id, err)
			}
			return msg.DoubleAck(attempt)
		}
	}

	target, err := c.Services.ResolveEventTarget(attempt, &sm.ResolveEventTargetRequest{ServiceName: "agent"})
	if err == nil && event.Kind == "chat" && !target.AllowUserControl {
		err = errors.New("目标未开放用户控制")
	}
	if err == nil {
		// 先绑定目标，允许 Agent 的结果回调先于 HTTP 接收确认到达。
		err = c.Events.SetTarget(attempt, id, target.ServiceId)
		if err == nil {
			err = delivery.Send(attempt, target.Url, id, msg.Data())
		} else if !errors.Is(err, model.ErrTargetConflict) {
			return retryStorage(c, msg, id, err)
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if event.Kind == "chat" && err == nil {
		// 不阻塞下一条聊天。由回调事务确认投递；未确认时保留原消息，延迟后检查或重投。
		row, readErr := c.Events.Get(attempt, id)
		if readErr != nil {
			return retryStorage(c, msg, id, readErr)
		}
		if row.DeliveryStatus == model.DeliveryPending {
			return msg.NakWithDelay(c.QueueConfig.RetryDelay)
		}
		return msg.DoubleAck(attempt)
	}
	record := c.Events.MarkDelivered
	if err != nil {
		logx.Errorf("事件 %s 第 %d 次投递失败：%v", id, meta.NumDelivered, err)
		if meta.NumDelivered < uint64(c.QueueConfig.MaxAttempts) {
			return msg.NakWithDelay(c.QueueConfig.RetryDelay)
		}
		record = c.Events.MarkDeliveryFailed
	}
	// 投递已有明确结果时只重试写库，避免写库失败再次触发 HTTP 请求。
	for ctx.Err() == nil {
		save, stop := context.WithTimeout(ctx, 5*time.Second)
		err = record(save, id)
		stop()
		if err == nil {
			return msg.DoubleAck(ctx)
		}
		logx.Errorf("事件 %s 记录投递状态失败：%v", id, err)
		if err := msg.InProgress(); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(c.QueueConfig.RetryDelay):
		}
	}
	return ctx.Err()
}

func retryStorage(c *svc.ServiceContext, msg jetstream.Msg, id string, err error) error {
	logx.Errorf("事件 %s 存储暂不可用：%v", id, err)
	return msg.NakWithDelay(c.QueueConfig.RetryDelay)
}
