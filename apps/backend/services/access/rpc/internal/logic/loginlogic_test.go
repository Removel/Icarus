package logic

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/accesspb"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/internal/svc"
	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
)

func TestLoginInvalidRequest(t *testing.T) {
	l := NewLoginLogic(t.Context(), &svc.ServiceContext{})
	id := uuid.NewString()
	for _, tc := range []struct {
		username, password, deviceID string
		code                         int32
	}{
		{"alice", "test", "", 100002},
		{"alice", "test", "not-uuid", 100001},
		{"alice", "test", "550e8400-e29b-11d4-a716-446655440000", 100001},
		{"alice", "", id, 100002},
		{"   ", "test", id, 100002},
		{strings.Repeat("名", 65), "test", id, 100001},
	} {
		resp, err := l.Login(&accesspb.LoginRequest{Username: tc.username, Password: tc.password, DeviceId: tc.deviceID})
		if err != nil || resp.GetCode() != tc.code || resp.GetData() != nil {
			t.Fatalf("参数校验失败: %v %v", resp, err)
		}
	}
}

func TestLoginPostgres(t *testing.T) {
	dsn := os.Getenv("ICARUS_BACKEND_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("仅使用显式指定的隔离 PostgreSQL 测试库")
	}
	db, err := common.OpenPostgres(dsn, "")
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	schema := "test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	sql, err := os.ReadFile("../../../../../migrations/00001_access.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"CREATE SCHEMA " + schema, "SET LOCAL search_path TO " + schema, string(sql)} {
		if err := tx.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	identities := model.NewIdentityModel(tx)
	if err := svc.InitIdentity(identities, "alice", " test "); err != nil {
		t.Fatal(err)
	}
	if err := svc.InitIdentity(identities, "renamed", "changed"); err != nil {
		t.Fatal(err)
	}
	user, err := identities.FindUserByUsername(t.Context(), "alice")
	if err != nil {
		t.Fatal(err)
	}
	if user == nil || user.ID == uuid.Nil || user.Username == nil || *user.Username != "alice" || !user.Enabled {
		t.Fatal("重复初始化后应保留原有用户及数据库生成的 ID")
	}
	r := miniredis.RunT(t)
	cache := common.NewRedis(common.RedisConfig{Addr: r.Addr()})
	defer cache.Close()
	l := NewLoginLogic(t.Context(), &svc.ServiceContext{
		IdentityModel: identities,
		LoginModel:    model.NewLoginModel(cache),
	})
	device := uuid.NewString()
	login := func(user, password, id string, code int32) string {
		t.Helper()
		res, err := l.Login(&accesspb.LoginRequest{Username: user, Password: password, DeviceId: id})
		if err != nil || res.GetCode() != code {
			t.Fatalf("期望业务码 %d，实际 %d, err=%v", code, res.GetCode(), err)
		}
		if code != 0 && res.GetData() != nil {
			t.Fatal("失败时不应返回密钥")
		}
		return res.GetData().GetAccessKey()
	}
	key := "auth:login:" + device
	first := login("alice", " test ", device, 0)
	if first == "" || r.TTL(key) != 30*24*time.Hour {
		t.Fatal("未正确创建登录态")
	}
	r.FastForward(time.Hour)
	login("alice", "test", device, 100006)
	login("other", " test ", device, 100006)
	if value, _ := r.Get(key); value != first || r.TTL(key) != 30*24*time.Hour-time.Hour {
		t.Fatal("失败不应更改原登录态")
	}
	second := login("alice", " test ", strings.ToUpper(device), 0)
	login("alice", " test ", uuid.NewString(), 0)
	if value, _ := r.Get(key); value != second || first == second || len(r.Keys()) != 2 || r.TTL(key) != 30*24*time.Hour {
		t.Fatal("重复登录应覆盖原密钥并续期，不应影响其他设备")
	}
	if err := tx.Model(user).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	login("alice", " test ", device, 100007)
	if err := tx.Model(user).Update("enabled", true).Error; err != nil {
		t.Fatal(err)
	}
	cache.Close()
	login("alice", " test ", device, 900004)
	tx.Rollback()
	login("alice", " test ", device, 900004)
}
