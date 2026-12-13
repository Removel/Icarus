package svc

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/access"
	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/internal/rule"
	"github.com/zeromicro/go-zero/zrpc"
)

type ServiceContext struct {
	Config config.Config
	Access access.Access
	Rules  *rule.Manager
	pool   *sql.DB
}

func NewServiceContext(c config.Config) (*ServiceContext, error) {
	for name, addr := range c.Targets {
		u, err := url.Parse(addr)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil ||
			(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" ||
			name == "" || name == "proxy" || strings.ContainsAny(name, "/{} ?#%") {
			return nil, fmt.Errorf("目标配置无效：%s", name)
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
	manager, err := rule.Open(db, c.Targets)
	if err != nil {
		pool.Close()
		return nil, err
	}
	return &ServiceContext{Config: c, Access: access.NewAccess(zrpc.MustNewClient(c.AccessRPC)), Rules: manager, pool: pool}, nil
}

func (s *ServiceContext) Close() { s.pool.Close() }
