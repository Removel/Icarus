package testutil

import (
	"context"
	"testing"
	"time"

	pb "github.com/Removel/Icarus/apps/backend/services/event/rpc/eventpb"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/event/rpc/internal/svc"
	sm "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"github.com/google/uuid"
	natsserver "github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/zeromicro/go-zero/core/conf"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func StartNATS(t *testing.T) string {
	t.Helper()
	s, err := natsserver.NewServer(&natsserver.Options{Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: t.TempDir(), NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	go s.Start()
	t.Cleanup(func() { s.Shutdown(); s.WaitForShutdown() })
	if !s.ReadyForConnections(5 * time.Second) {
		t.Fatal("JetStream 启动超时")
	}
	return s.ClientURL()
}

const SourceID = "394bd0ca-6903-4165-84d2-63698511ffe0"

const AgentID = "3a9dcf8c-ef3c-4c38-b042-aa5c1b492b59"

type Registry struct {
	sm.ServiceManageClient
	URL              string
	AllowUserControl bool
}

func (r Registry) VerifyServiceKey(ctx context.Context, _ *sm.Empty, _ ...grpc.CallOption) (*sm.ServiceIdentity, error) {
	md, _ := metadata.FromOutgoingContext(ctx)
	values := md.Get("authorization")
	if len(values) != 1 {
		return nil, status.Error(codes.Unauthenticated, "缺少凭据")
	}
	identity := &sm.ServiceIdentity{ServiceId: SourceID, ServiceName: "sensor", Enabled: true}
	switch values[0] {
	case "Bearer sk_test":
		identity.KeyType = sm.KeyType_KEY_TYPE_SERVICE
	case "Bearer sk_agent":
		identity.ServiceId, identity.ServiceName = AgentID, "agent"
		identity.KeyType = sm.KeyType_KEY_TYPE_SERVICE
	case "Bearer uk_test", "Bearer uk_webui":
		identity.KeyType = sm.KeyType_KEY_TYPE_USER
		identity.AllowUserControl = true
		if values[0] == "Bearer uk_webui" {
			identity.ServiceId, identity.ServiceName = "4f4957fa-9459-4530-9364-809b57f4115d", "webui"
		}
	default:
		return nil, status.Error(codes.Unauthenticated, "凭据无效")
	}
	return identity, nil
}

func (r Registry) ResolveEventTarget(ctx context.Context, in *sm.ResolveEventTargetRequest, _ ...grpc.CallOption) (*sm.ResolveEventTargetResponse, error) {
	if in.ServiceName != "agent" || r.URL == "" {
		return nil, status.Error(codes.FailedPrecondition, "目标离线")
	}
	return &sm.ResolveEventTargetResponse{ServiceId: AgentID, Url: r.URL, AllowUserControl: r.AllowUserControl}, nil
}

func Fixture(t *testing.T) (*svc.ServiceContext, jetstream.Stream, *gorm.DB) {
	t.Helper()
	var cfg config.Config
	if err := conf.Load("../../etc/event.yaml", &cfg); err != nil {
		t.Fatal(err)
	}
	cfg.Queue.URL, cfg.Queue.RetryDelay, cfg.Queue.MaxAttempts = StartNATS(t), 20*time.Millisecond, 3
	c, err := svc.NewServiceContext(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	c.Services = Registry{}
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { pool.Close() })
	if err := db.AutoMigrate(&model.Event{}); err != nil {
		t.Fatal(err)
	}
	c.Events = model.NewStore(db)
	conn, err := nats.Connect(cfg.Queue.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(conn.Close)
	js, err := jetstream.New(conn)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := js.Stream(t.Context(), cfg.Queue.Stream)
	if err != nil {
		t.Fatal(err)
	}
	return c, stream, db
}

func ReportContext(t *testing.T, key string) context.Context {
	return metadata.NewIncomingContext(t.Context(), metadata.Pairs("authorization", "Bearer "+key, "service_id", "forged"))
}

func StoreEvent(t *testing.T, store *model.Store, source string) *pb.IncomingEvent {
	t.Helper()
	in := &pb.IncomingEvent{
		EventId: uuid.NewString(), ServiceId: source, Source: "webui", IdentityType: "user",
		Kind: "observation", Sender: "用户", UserId: new("alice"), Priority: "urgent", Content: "查询日程",
		Metadata: map[string]string{"topic": "日程"}, OccurredAt: "2026-12-17T02:00:00Z",
	}
	if created, err := store.Create(t.Context(), in); err != nil || !created {
		t.Fatalf("创建测试事件失败：%v", err)
	}
	return in
}

func ChatRequest() *pb.ReportEventRequest {
	return &pb.ReportEventRequest{
		Kind: "chat", Sender: "webui", Content: "请分析这份代码", WorkspaceKey: new("acbd1234"),
		SessionId: new("mine"), SubmissionId: new("submit-1"),
	}
}
