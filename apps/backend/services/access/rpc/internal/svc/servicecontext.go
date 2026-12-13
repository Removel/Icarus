package svc

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/agentmanage"

	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/zrpc"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

type ServiceContext struct {
	Manager       agentmanage.AgentManage
	VerifyKey     string
	IdentityModel *model.IdentityModel
	LoginModel    *model.LoginModel

	db    *gorm.DB
	redis *redis.Client
}

func NewServiceContext(c config.Config, verifyKey string) (*ServiceContext, error) {
	db, err := common.OpenPostgres(c.PostgresDSN, os.Getenv("ICARUS_BACKEND_POSTGRES_PASSWORD"))
	if err != nil {
		return nil, err
	}
	cache := common.NewRedis(c.LoginRedis)
	ctx := &ServiceContext{
		Manager:       agentmanage.NewAgentManage(zrpc.MustNewClient(c.AgentManageRPC)),
		VerifyKey:     verifyKey,
		IdentityModel: model.NewIdentityModel(db),
		LoginModel:    model.NewLoginModel(cache),
		db:            db,
		redis:         cache,
	}
	username := os.Getenv("ICARUS_BACKEND_INITIAL_USERNAME")
	password := os.Getenv("ICARUS_BACKEND_INITIAL_PASSWORD")
	if username != "" || password != "" {
		if err := InitIdentity(ctx.IdentityModel, username, password); err != nil {
			ctx.Close()
			return nil, err
		}
	}
	return ctx, nil
}

// InitIdentity 校验部署配置并计算密码散列，持久化由 IdentityModel 负责。
func InitIdentity(identities *model.IdentityModel, username, password string) error {
	username = strings.TrimSpace(username)
	if username == "" || password == "" {
		return errors.New("必须同时设置初始用户名和密码")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return identities.InitIdentity(context.Background(), username, string(hash))
}

func (s *ServiceContext) Close() {
	s.redis.Close()
	if pool, err := s.db.DB(); err == nil {
		pool.Close()
	}
}
