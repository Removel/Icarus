package main

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/server"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/svc"
	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"github.com/alicebob/miniredis/v2"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func managementFixture(t *testing.T) (*server.ServiceManageServer, *svc.ServiceContext, *miniredis.Miniredis) {
	t.Helper()
	t.Setenv("ICARUS_BACKEND_AGENT_KEY_ENCRYPTION_KEY", strings.Repeat("ab", 32))
	r := miniredis.RunT(t)
	c, err := svc.NewServiceContext(config.Config{PostgresDSN: "host=localhost", RedisAddr: r.Addr(), StatusTTL: 90 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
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
	if err := db.AutoMigrate(&model.Service{}); err != nil {
		t.Fatal(err)
	}
	c.Services = model.NewStore(db)
	return server.NewServiceManageServer(c), c, r
}

func statusFixture(t *testing.T) (pb.ServiceManageClient, *pb.CreateServiceResponse, *miniredis.Miniredis) {
	t.Helper()
	s, c, r := managementFixture(t)
	created, err := s.CreateService(t.Context(), &pb.CreateServiceRequest{ServiceName: "sensor", AllowUserControl: true})
	if err != nil {
		t.Fatal(err)
	}
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer(grpc.UnaryInterceptor(serviceAuth(c.Services)))
	pb.RegisterServiceManageServer(server, s)
	go server.Serve(listener)
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///servicemanage", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return pb.NewServiceManageClient(conn), created, r
}
