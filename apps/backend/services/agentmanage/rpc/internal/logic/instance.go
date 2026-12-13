package logic

import (
	"context"
	"errors"
	"time"

	pb "github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/agentmanagepb"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/internal/svc"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func lookup(ctx context.Context, s *svc.ServiceContext, raw string) (*model.Instance, error) {
	id, err := deviceID(raw)
	if err != nil {
		return nil, err
	}
	i, err := s.Instances.Get(ctx, id)
	if err != nil {
		return nil, storageError(err)
	}
	return i, nil
}

func summary(i model.Instance) *pb.Agent {
	return &pb.Agent{
		DeviceId:  i.DeviceID,
		Name:      i.Name,
		Endpoint:  i.Endpoint,
		Enabled:   i.Enabled,
		CreatedAt: i.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt: i.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

func changed(err error) (*pb.Empty, error) {
	if err != nil {
		return nil, storageError(err)
	}
	return &pb.Empty{}, nil
}

func storageError(err error) error {
	switch {
	case errors.Is(err, model.ErrInstanceNotFound):
		return status.Error(codes.NotFound, "实例不存在")
	case errors.Is(err, context.DeadlineExceeded):
		return status.Error(codes.DeadlineExceeded, "操作超时")
	default:
		return status.Error(codes.Internal, "存储服务异常")
	}
}
