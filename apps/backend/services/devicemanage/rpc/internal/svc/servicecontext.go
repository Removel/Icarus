package svc

import (
	"context"
	"database/sql"
	"os"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/model"

	"github.com/redis/go-redis/v9"
)

type Devices interface {
	List(context.Context) ([]model.Device, error)
	CreateDevice(context.Context, string, string, bool) error
	RecordLogin(context.Context, string) error
	DeleteDevice(context.Context, string) error
	PairExisting(context.Context, string, func() error) error
	Unpair(context.Context, string) error
	Rename(context.Context, string, string) error
	Get(context.Context, string) (*model.Device, error)
}

type ServiceContext struct {
	Devices Devices
	Pairs   *model.Pairs

	db    *sql.DB
	cache *redis.Client
}

func NewServiceContext(c config.Config) (*ServiceContext, error) {
	db, err := common.OpenPostgres(c.PostgresDSN, os.Getenv("ICARUS_BACKEND_POSTGRES_PASSWORD"))
	if err != nil {
		return nil, err
	}
	pool, err := db.DB()
	if err != nil {
		return nil, err
	}
	cache := common.NewRedis(c.PairRedis)
	return &ServiceContext{
		Devices: model.NewStore(db),
		Pairs:   model.NewPairs(cache),

		db:    pool,
		cache: cache,
	}, nil
}

func (s *ServiceContext) Close() {
	s.cache.Close()
	s.db.Close()
}
