package svc

import (
	"os"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanage"

	"github.com/zeromicro/go-zero/zrpc"
	"google.golang.org/grpc"
)

type ServiceContext struct {
	Manager      devicemanage.DeviceManage
	AccessRPCKey string
	User         *model.User
	Sessions     *model.SessionModel

	managerConn *grpc.ClientConn
}

func NewServiceContext(c config.Config) (*ServiceContext, error) {
	key, err := common.LoadAccessRPCKey()
	if err != nil {
		return nil, err
	}
	user, err := model.NewUser(os.Getenv("ICARUS_BACKEND_USERNAME"), os.Getenv("ICARUS_BACKEND_PASSWORD"))
	if err != nil {
		return nil, err
	}
	client, err := zrpc.NewClient(c.DeviceManageRPC)
	if err != nil {
		return nil, err
	}
	manager := devicemanage.NewDeviceManage(client)
	return &ServiceContext{
		Manager:      manager,
		AccessRPCKey: key,
		User:         user,
		Sessions:     model.NewSessionModel(manager, key),
		managerConn:  client.Conn(),
	}, nil
}

func (s *ServiceContext) Close() {
	if s.managerConn != nil {
		s.managerConn.Close()
	}
}
