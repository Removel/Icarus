package main

import (
	"context"
	"testing"

	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"google.golang.org/grpc/metadata"
)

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
