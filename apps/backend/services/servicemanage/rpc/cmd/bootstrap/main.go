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
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/credential"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/logic"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/svc"
	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"
	"net/url"

	"gorm.io/gorm"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dsn := os.Getenv("ICARUS_BACKEND_DSN")
	if dsn == "" {
		return errors.New("请设置 ICARUS_BACKEND_DSN")
	}
	db, err := common.OpenPostgres(dsn, os.Getenv("ICARUS_BACKEND_POSTGRES_PASSWORD"))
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
		requests := []*pb.CreateServiceRequest{
			{ServiceName: "webui", AllowUserControl: true},
			{ServiceName: "agent", AllowUserControl: true, Url: agentURL},
		}
		memURL := os.Getenv("ICARUS_BACKEND_MEM_URL")
		if memURL != "" {
			requests = append(requests, &pb.CreateServiceRequest{ServiceName: "mem", AllowUserControl: true, Url: memURL})
		}
		for _, req := range requests {
			name := req.ServiceName
			row, err := store.ByName(ctx, name)
			if err == nil {
				if row.UserKeyHash != nil {
					plain, err := keyCipher.Open(nil, nil, row.UserKeyEncrypted, []byte("user:"+row.ServiceID))
					if err != nil || credential.Hash(string(plain)) != *row.UserKeyHash {
						return fmt.Errorf("%s 已存在，无法用当前主密钥验证凭据，请检查 .env", name)
					}
				}
				if memURL != "" && req.Url != "" && (row.URL == nil || *row.URL != req.Url) {
					u, err := url.Parse(req.Url)
					if err != nil || u.Scheme != "http" || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost") || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
						return fmt.Errorf("%s 本机地址无效", name)
					}
					if _, err := store.Update(ctx, row.ServiceID, func(s *model.Service) error { s.URL = &req.Url; return nil }); err != nil {
						return err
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
			// The CLI owns this staging directory. No matching row means the prior
			// transaction never committed. Preserve the file outside the import path.
			if memURL != "" {
				if err := os.Rename(path, path+".uncommitted-"+out.Service.ServiceId); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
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
