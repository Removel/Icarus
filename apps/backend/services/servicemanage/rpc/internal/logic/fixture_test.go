package logic_test

import (
	"context"
	"net"
	"testing"

	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/server"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/testutil"
	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"github.com/alicebob/miniredis/v2"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/test/bufconn"
)

func statusFixture(t *testing.T) (pb.ServiceManageClient, *pb.CreateServiceResponse, *miniredis.Miniredis) {
	t.Helper()
	s, c, r := testutil.ManagementFixture(t)
	created, err := s.CreateService(t.Context(), &pb.CreateServiceRequest{ServiceName: "sensor", AllowUserControl: true})
	if err != nil {
		t.Fatal(err)
	}
	listener := bufconn.Listen(1 << 20)
	rpcServer := grpc.NewServer(grpc.UnaryInterceptor(server.ServiceAuth(c.Services)))
	pb.RegisterServiceManageServer(rpcServer, s)
	go rpcServer.Serve(listener)
	t.Cleanup(rpcServer.Stop)
	conn, err := grpc.NewClient("passthrough:///servicemanage", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return pb.NewServiceManageClient(conn), created, r
}

func agentContext(t *testing.T, client pb.ServiceManageClient, user context.Context) context.Context {
	t.Helper()
	agent, err := client.CreateService(user, &pb.CreateServiceRequest{ServiceName: "agent"})
	if err != nil {
		t.Fatal(err)
	}
	return metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+agent.Keys.ServiceKey)
}

func registerToolService(t *testing.T, client pb.ServiceManageClient, user context.Context, name, baseURL string) *pb.CreateServiceResponse {
	t.Helper()
	created, err := client.CreateService(user, &pb.CreateServiceRequest{ServiceName: name, Url: baseURL, AllowAgentControl: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+created.Keys.ServiceKey)
	_, err = client.ReportStatus(ctx, &pb.ReportStatusRequest{Capabilities: []*pb.Capability{{
		Name: "read", Description: "读取数据", Parameters: `{"type":"object","properties":{"id":{"type":"integer"}},"required":["id"]}`,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	return created
}
