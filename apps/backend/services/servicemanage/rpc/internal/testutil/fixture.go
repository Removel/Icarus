package testutil

import (
	"strings"
	"testing"
	"time"

	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/server"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/svc"

	"github.com/alicebob/miniredis/v2"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func ManagementFixture(t *testing.T) (*server.ServiceManageServer, *svc.ServiceContext, *miniredis.Miniredis) {
	t.Helper()
	t.Setenv("ICARUS_BACKEND_AGENT_KEY_ENCRYPTION_KEY", strings.Repeat("ab", 32))
	r := miniredis.RunT(t)
	c, err := svc.NewServiceContext(config.Config{PostgresDSN: "host=localhost", RedisAddr: r.Addr(), StatusTTL: 90 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { pool.Close() })
	if err := db.AutoMigrate(&model.Service{}); err != nil {
		t.Fatal(err)
	}
	c.Services = model.NewStore(db)
	return server.NewServiceManageServer(c), c, r
}
