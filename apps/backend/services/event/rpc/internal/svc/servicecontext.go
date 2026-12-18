package svc

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"time"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/common/nats"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/model"
	sm "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"github.com/nats-io/nats.go/jetstream"
	"github.com/zeromicro/go-zero/zrpc"
	"google.golang.org/grpc"
)

type ServiceContext struct {
	Events      *model.Store
	Services    sm.ServiceManageClient
	Queue       *nats.Client
	QueueConfig config.QueueConfig
	db          *sql.DB
	conn        *grpc.ClientConn
}

func NewServiceContext(c config.Config) (*ServiceContext, error) {
	q := c.Queue
	if q.URL == "" || q.Stream == "" || q.Subject == "" || q.Consumer == "" || q.MaxAttempts < 1 || q.RetryDelay <= 0 ||
		q.UrgentSubject == "" || q.UrgentConsumer == "" || q.Subject == q.UrgentSubject || q.Consumer == q.UrgentConsumer {
		return nil, errors.New("事件队列配置无效")
	}
	db, err := common.OpenPostgres(c.PostgresDSN, os.Getenv("ICARUS_BACKEND_POSTGRES_PASSWORD"))
	if err != nil {
		return nil, err
	}
	pool, err := db.DB()
	if err != nil {
		return nil, err
	}
	client, err := zrpc.NewClient(c.ServiceManageRPC)
	if err != nil {
		pool.Close()
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	queue, err := nats.Open(ctx, q.URL, jetstream.StreamConfig{
		Name: q.Stream, Subjects: []string{q.Subject, q.UrgentSubject}, Storage: jetstream.FileStorage,
		Retention: jetstream.WorkQueuePolicy, Discard: jetstream.DiscardNew,
	})
	if err != nil {
		client.Conn().Close()
		pool.Close()
		return nil, err
	}
	return &ServiceContext{
		Events: model.NewStore(db), Services: sm.NewServiceManageClient(client.Conn()),
		Queue: queue, QueueConfig: q, db: pool, conn: client.Conn(),
	}, nil
}

func (s *ServiceContext) Close() error {
	s.Queue.Close()
	return errors.Join(s.conn.Close(), s.db.Close())
}
