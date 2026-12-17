package svc

import (
	"crypto/cipher"
	"database/sql"
	"errors"
	"os"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/credential"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/model"

	"github.com/redis/go-redis/v9"
)

type ServiceContext struct {
	KeyCipher cipher.AEAD
	Services  *model.Store
	Statuses  *model.StatusStore
	db        *sql.DB
	redis     *redis.Client
}

func NewServiceContext(c config.Config) (*ServiceContext, error) {
	if c.StatusTTL <= 0 {
		return nil, errors.New("StatusTTL 必须大于零")
	}
	var keyCipher cipher.AEAD
	if key := os.Getenv("ICARUS_BACKEND_AGENT_KEY_ENCRYPTION_KEY"); key != "" {
		var err error
		keyCipher, err = credential.NewKeyCipher(key)
		if err != nil {
			return nil, err
		}
	}
	db, err := common.OpenPostgres(c.PostgresDSN, os.Getenv("ICARUS_BACKEND_POSTGRES_PASSWORD"))
	if err != nil {
		return nil, err
	}
	pool, err := db.DB()
	if err != nil {
		return nil, err
	}
	client := common.OpenRedis(c.RedisAddr, os.Getenv("ICARUS_BACKEND_REDIS_PASSWORD"))
	return &ServiceContext{
		KeyCipher: keyCipher,
		Services:  model.NewStore(db),
		Statuses:  model.NewStatusStore(client, c.StatusTTL),
		db:        pool,
		redis:     client,
	}, nil
}

func (s *ServiceContext) Close() error {
	return errors.Join(s.redis.Close(), s.db.Close())
}
