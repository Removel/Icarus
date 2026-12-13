package svc

import (
	"context"
	"database/sql"
	"errors"
	"os"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/internal/model"

	"github.com/redis/go-redis/v9"
)

type Instances interface {
	List(context.Context) ([]model.Instance, error)
	Update(context.Context, model.Instance) error
	Enable(context.Context, string, bool) error
	Delete(context.Context, string) error
	UpsertInstance(context.Context, model.Instance) error
	Get(context.Context, string) (*model.Instance, error)
}

type ServiceContext struct {
	Instances Instances
	Pairs     *model.Pairs
	Allowed   map[string]bool
	db        *sql.DB
	cache     *redis.Client
}

func NewServiceContext(c config.Config) (*ServiceContext, error) {
	allowed := make(map[string]bool)
	for _, addr := range c.AllowedEndpoints {
		root := config.Root(addr)
		if root == "" {
			return nil, errors.New("AllowedEndpoints 含无效地址")
		}
		allowed[root] = true
	}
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
		Instances: model.NewStore(db),
		Pairs:     model.NewPairs(cache),
		Allowed:   allowed,
		db:        pool,
		cache:     cache,
	}, nil
}

func (s *ServiceContext) Close() {
	s.cache.Close()
	s.db.Close()
}
