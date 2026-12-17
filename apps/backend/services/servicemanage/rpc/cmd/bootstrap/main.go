// bootstrap 仅在初始化时本地运行，不暴露免鉴权的注册接口。
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/credential"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/logic"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/svc"
	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"github.com/zeromicro/go-zero/core/conf"
	"gorm.io/gorm"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	var c config.Config
	if err := conf.Load("services/servicemanage/rpc/etc/servicemanage.yaml", &c); err != nil {
		return err
	}
	db, err := common.OpenPostgres(c.PostgresDSN, os.Getenv("ICARUS_BACKEND_POSTGRES_PASSWORD"))
	if err != nil {
		return err
	}
	pool, err := db.DB()
	if err != nil {
		return err
	}
	defer pool.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return seed(ctx, db, ".bootstrap", os.Getenv("ICARUS_BACKEND_AGENT_KEY_ENCRYPTION_KEY"), os.Getenv("ICARUS_BACKEND_AGENT_URL"))
}

func seed(ctx context.Context, db *gorm.DB, dir, key, agentURL string) error {
	keyCipher, err := credential.NewKeyCipher(key)
	if err != nil {
		return err
	}
	var created []string
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		store := model.NewStore(tx)
		register := logic.NewCreateServiceLogic(ctx, &svc.ServiceContext{Services: store, KeyCipher: keyCipher})
		for _, req := range []*pb.CreateServiceRequest{
			{ServiceName: "webui", AllowUserControl: true},
			{ServiceName: "agent", AllowUserControl: true, Url: agentURL},
		} {
			name := req.ServiceName
			row, err := store.ByName(ctx, name)
			if err == nil {
				if row.UserKeyHash != nil {
					plain, err := keyCipher.Open(nil, nil, row.UserKeyEncrypted, []byte("user:"+row.ServiceID))
					if err != nil || credential.Hash(string(plain)) != *row.UserKeyHash {
						return fmt.Errorf("%s 已存在，无法用当前主密钥验证凭据，请检查 .env", name)
					}
				}
				continue
			}
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			out, err := register.CreateService(req)
			if err != nil {
				return fmt.Errorf("注册 %s：%w", name, err)
			}
			path := filepath.Join(dir, name, ".env")
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				return err
			}
			file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return err
			}
			created = append(created, path)
			_, writeErr := fmt.Fprintf(file, "SERVICE_ID=%s\nSERVICE_KEY=%s\nUSER_KEY=%s\n", out.Service.ServiceId, out.Keys.ServiceKey, out.Keys.UserKey)
			if err := errors.Join(writeErr, file.Close()); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		for _, path := range created {
			err = errors.Join(err, os.Remove(path))
		}
		return err
	}
	for _, path := range created {
		fmt.Printf("已写入服务配置：%s\n", path)
	}
	return nil
}
