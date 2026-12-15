package svc

import (
	"context"
	"database/sql"
	"os"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/model"
)

type Devices interface {
	List(context.Context) ([]model.Device, error)
	CreateSession(context.Context, string, string, string, bool) (*model.Session, error)
	ReopenSession(context.Context, string, string, bool) (*model.Session, error)
	CheckSession(context.Context, string, string) (*model.Session, error)
	CloseSession(context.Context, string, string) (bool, error)
	RevokeSession(context.Context, string) error
	ListSessions(context.Context) ([]model.Session, error)
	Rename(context.Context, string, string) error
	UpdatePermissions(context.Context, string, bool, bool) error
	Get(context.Context, string) (*model.Device, error)
}

type ServiceContext struct {
	Devices Devices
	db      *sql.DB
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
	return &ServiceContext{Devices: model.NewStore(db), db: pool}, nil
}

func (s *ServiceContext) Close() {
	if s.db != nil {
		s.db.Close()
	}
}
