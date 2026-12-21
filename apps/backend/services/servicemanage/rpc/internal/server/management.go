package server

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/common/serviceauth"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/logic"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/model"
	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"google.golang.org/grpc"
)

func ServiceAuth(services *model.Store) grpc.UnaryServerInterceptor {
	return serviceauth.Unary(func(ctx context.Context, key string) (*pb.ServiceIdentity, error) {
		return logic.VerifyKey(ctx, services, key)
	}, map[string]pb.KeyType{
		pb.ServiceManage_CreateService_FullMethodName:   pb.KeyType_KEY_TYPE_USER,
		pb.ServiceManage_GetService_FullMethodName:      pb.KeyType_KEY_TYPE_USER,
		pb.ServiceManage_ListServices_FullMethodName:    pb.KeyType_KEY_TYPE_USER,
		pb.ServiceManage_UpdateService_FullMethodName:   pb.KeyType_KEY_TYPE_USER,
		pb.ServiceManage_DeleteService_FullMethodName:   pb.KeyType_KEY_TYPE_USER,
		pb.ServiceManage_ResetServiceKey_FullMethodName: pb.KeyType_KEY_TYPE_USER,
		pb.ServiceManage_ResolveProxy_FullMethodName:    pb.KeyType_KEY_TYPE_USER,
		pb.ServiceManage_ReportStatus_FullMethodName:    pb.KeyType_KEY_TYPE_SERVICE,
		pb.ServiceManage_Offline_FullMethodName:         pb.KeyType_KEY_TYPE_SERVICE,
		pb.ServiceManage_ListTools_FullMethodName:       pb.KeyType_KEY_TYPE_SERVICE,
		pb.ServiceManage_CallTool_FullMethodName:        pb.KeyType_KEY_TYPE_SERVICE,
	})
}
