package svc

import (
	"os"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanage"

	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/zrpc"
	"google.golang.org/grpc"
)

type ServiceContext struct {
	Manager      devicemanage.DeviceManage
	AccessRPCKey string
	User         *model.User
	LoginModel   *model.LoginModel

	managerConn *grpc.ClientConn
	redis       *redis.Client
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
	cache := common.NewRedis(c.LoginRedis)
	return &ServiceContext{
		Manager:      devicemanage.NewDeviceManage(client),
		AccessRPCKey: key,
		User:         user,
		LoginModel:   model.NewLoginModel(cache),
		managerConn:  client.Conn(),
		redis:        cache,
	}, nil
}

func (s *ServiceContext) Close() {
	s.redis.Close()
	s.managerConn.Close()
}
