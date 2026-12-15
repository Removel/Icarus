package model

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Removel/Icarus/apps/backend/common/testutil"
	"github.com/google/uuid"
)

func deviceDB(t *testing.T) *Store {
	t.Helper()
	db := testutil.Postgres(t, "../../../../../migrations/00005_device.sql", "../../../../../migrations/00006_device_auth.sql")
	return NewStore(db)
}

func testHash(value byte) string { return strings.Repeat(string(value), 64) }

func TestDeviceSessionPostgres(t *testing.T) {
	store := deviceDB(t)
	ctx := t.Context()
	columnTypes, err := store.db.Migrator().ColumnTypes(&Device{})
	if err != nil {
		t.Fatal(err)
	}
	columns := make([]string, len(columnTypes))
	for i, column := range columnTypes {
		columns[i] = column.Name()
	}
	wantColumns := []string{"device_id", "device_name", "user_last_login_at", "created_at", "updated_at",
		"access_key_hash", "login_expires_at", "allow_control", "local_agent"}
	if !slices.Equal(columns, wantColumns) {
		t.Fatalf("设备字段不符：%v", columns)
	}

	id := uuid.NewString()
	session, err := store.CreateSession(ctx, id, "电脑", testHash('a'), false)
	if err != nil || session.DeviceID != id || !session.AllowControl || session.LocalAgent || time.Until(session.LoginExpiresAt) < 29*24*time.Hour {
		t.Fatalf("首次登录状态错误：%+v %v", session, err)
	}
	if _, err := store.CheckSession(ctx, id, testHash('a')); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CheckSession(ctx, id, testHash('b')); !errors.Is(err, ErrSessionInvalid) {
		t.Fatalf("错误凭据应被拒绝：%v", err)
	}
	if err := store.UpdatePermissions(ctx, id, false, true); err != nil {
		t.Fatal(err)
	}
	session, err = store.ReopenSession(ctx, id, testHash('c'), false)
	if err != nil || session.AllowControl || session.LocalAgent {
		t.Fatalf("重新登录必须保留控制权限并使用本次 local_agent：%+v %v", session, err)
	}
	if _, err := store.CheckSession(ctx, id, testHash('a')); !errors.Is(err, ErrSessionInvalid) {
		t.Fatalf("旧密钥不应继续有效：%v", err)
	}
	if closed, err := store.CloseSession(ctx, id, testHash('a')); err != nil || closed {
		t.Fatalf("旧退出请求不能清除新会话：%t %v", closed, err)
	}
	if closed, err := store.CloseSession(ctx, id, testHash('c')); err != nil || !closed {
		t.Fatalf("当前会话退出失败：%t %v", closed, err)
	}
	if _, err := store.CheckSession(ctx, id, testHash('c')); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("退出后应无有效会话：%v", err)
	}
	device, err := store.Get(ctx, id)
	if err != nil || device.AccessKeyHash != nil || device.LoginExpiresAt != nil || device.AllowControl || device.LocalAgent || device.UserLastLoginAt == nil {
		t.Fatalf("退出不应删除设备或权限：%+v %v", device, err)
	}
	if sessions, err := store.ListSessions(ctx); err != nil || len(sessions) != 0 {
		t.Fatalf("退出设备不应出现在登录列表：%v %v", sessions, err)
	}
	if err := store.RevokeSession(ctx, uuid.NewString()); err != nil {
		t.Fatalf("撤销未知设备也应幂等成功：%v", err)
	}
	if _, err := store.ReopenSession(ctx, uuid.NewString(), testHash('d'), true); !errors.Is(err, ErrDeviceNotFound) {
		t.Fatalf("未知设备不能通过重新登录补建：%v", err)
	}
}

func TestSessionExpiryAndRenewPostgres(t *testing.T) {
	store := deviceDB(t)
	ctx := t.Context()
	id := uuid.NewString()
	if _, err := store.CreateSession(ctx, id, "长期设备", testHash('a'), true); err != nil {
		t.Fatal(err)
	}
	if err := store.db.Model(&Device{}).Where("device_id = ?", id).
		UpdateColumn("login_expires_at", time.Now().Add(8*24*time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	session, err := store.CheckSession(ctx, id, testHash('a'))
	if err != nil || time.Until(session.LoginExpiresAt) > 9*24*time.Hour {
		t.Fatalf("剩余超过 7 天不应续期：%+v %v", session, err)
	}
	if err := store.db.Model(&Device{}).Where("device_id = ?", id).
		UpdateColumn("login_expires_at", time.Now().Add(6*24*time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	session, err = store.CheckSession(ctx, id, testHash('a'))
	if err != nil || time.Until(session.LoginExpiresAt) < 29*24*time.Hour {
		t.Fatalf("进入续期窗口后应恢复 30 天：%+v %v", session, err)
	}
	if err := store.db.Model(&Device{}).Where("device_id = ?", id).
		UpdateColumn("login_expires_at", time.Now().Add(-time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := store.CheckSession(ctx, id, testHash('a')); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("过期会话不能通过或续期：%v", err)
	}
	device, err := store.Get(ctx, id)
	if err != nil || device.AccessKeyHash == nil || device.LoginExpiresAt == nil || !device.LocalAgent {
		t.Fatalf("逻辑过期不应删除设备或修改权限：%+v %v", device, err)
	}
	if sessions, err := store.ListSessions(ctx); err != nil || len(sessions) != 0 {
		t.Fatalf("过期会话不应出现在登录列表：%v %v", sessions, err)
	}
}

func TestDeviceProfileUpdatesPostgres(t *testing.T) {
	store := deviceDB(t)
	ctx := t.Context()
	id := uuid.NewString()
	if _, err := store.CreateSession(ctx, id, "电脑", testHash('a'), false); err != nil {
		t.Fatal(err)
	}
	if err := store.Rename(ctx, id, "新名称"); err != nil {
		t.Fatal(err)
	}
	before, _ := store.Get(ctx, id)
	if err := store.Rename(ctx, id, "新名称"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdatePermissions(ctx, id, true, false); err != nil {
		t.Fatal(err)
	}
	after, _ := store.Get(ctx, id)
	if after.DeviceName != "新名称" || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatalf("同名或同权限更新不应刷新时间：%v %v", before.UpdatedAt, after.UpdatedAt)
	}
	if rows, err := store.List(ctx); err != nil || len(rows) != 1 {
		t.Fatalf("设备列表错误：%v %v", rows, err)
	}
	if err := store.UpdatePermissions(ctx, uuid.NewString(), true, true); !errors.Is(err, ErrDeviceNotFound) {
		t.Fatalf("未知设备权限更新应返回不存在：%v", err)
	}
}
