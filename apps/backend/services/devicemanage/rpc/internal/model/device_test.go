package model

import (
	"errors"
	"slices"
	"testing"

	"github.com/Removel/Icarus/apps/backend/common/testutil"
	"github.com/google/uuid"
)

func TestDevicePostgres(t *testing.T) {
	db := testutil.Postgres(t, "../../../../../migrations/00005_device.sql")
	ctx := t.Context()
	store := NewStore(db)
	var columns []string
	if err := db.Raw(`SELECT column_name FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'device' ORDER BY ordinal_position`).Scan(&columns).Error; err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(columns, []string{"device_id", "device_name", "service_paired", "user_last_login_at", "created_at", "updated_at"}) {
		t.Fatalf("设备字段不符：%v", columns)
	}
	var id string
	if err := db.Raw(`INSERT INTO device (device_name) VALUES ('电脑') RETURNING device_id`).Scan(&id).Error; err != nil || uuid.Validate(id) != nil {
		t.Fatalf("未自动生成设备 ID：%q %v", id, err)
	}
	get := func(id string) *Device {
		t.Helper()
		d, err := store.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	if d := get(id); d.ServicePaired || d.UserLastLoginAt != nil || d.CreatedAt.IsZero() || d.UpdatedAt.IsZero() {
		t.Fatal("新设备不应默认配对或登录")
	}
	if err := store.RecordLogin(ctx, id); err != nil {
		t.Fatal(err)
	}
	invalid := errors.New("无效配对码")
	if err := store.PairExisting(ctx, id, func() error { return invalid }); !errors.Is(err, invalid) || get(id).ServicePaired {
		t.Fatalf("配对码无效时不应改变配对状态：%v", err)
	}
	consumed := 0
	consume := func() error { consumed++; return nil }
	if err := store.PairExisting(ctx, id, consume); err != nil {
		t.Fatal(err)
	}
	before := get(id).UpdatedAt
	if err := store.PairExisting(ctx, id, consume); !errors.Is(err, ErrAlreadyPaired) || consumed != 1 || !get(id).UpdatedAt.Equal(before) {
		t.Fatalf("已配对设备不应再次消费配对码或更新资料：%v，消费次数 %d", err, consumed)
	}
	if d := get(id); !d.ServicePaired || d.UserLastLoginAt == nil || d.DeviceName != "电脑" {
		t.Fatal("配对不能覆盖登录记录或改名")
	}
	if err := store.Rename(ctx, id, "新名称"); err != nil {
		t.Fatal(err)
	}
	if d := get(id); d.DeviceName != "新名称" || !d.ServicePaired || d.UserLastLoginAt == nil {
		t.Fatal("修改名称不能改变服务配对或登录记录")
	}
	before = get(id).UpdatedAt
	if err := store.Rename(ctx, id, "新名称"); err != nil || !get(id).UpdatedAt.Equal(before) {
		t.Fatalf("同名更新不应改时间：%v", err)
	}
	if err := store.Unpair(ctx, id); err != nil {
		t.Fatal(err)
	}
	before = get(id).UpdatedAt
	if err := store.Unpair(ctx, id); err != nil || !get(id).UpdatedAt.Equal(before) {
		t.Fatalf("重复解绑不应改时间：%v", err)
	}
	if d := get(id); d.ServicePaired || d.UserLastLoginAt == nil {
		t.Fatal("解除配对不能删除登录记录")
	}
	other := uuid.NewString()
	if err := store.RecordLogin(ctx, other); !errors.Is(err, ErrDeviceNotFound) {
		t.Fatalf("未知 ID：%v", err)
	}
	if err := store.CreateDevice(ctx, other, "家庭电脑", true); err != nil {
		t.Fatal(err)
	}
	if d := get(other); !d.ServicePaired || d.UserLastLoginAt != nil {
		t.Fatal("先配对不能标记用户登录")
	}
	if err := store.RecordLogin(ctx, other); err != nil {
		t.Fatal(err)
	}
	if d := get(other); !d.ServicePaired || d.UserLastLoginAt == nil {
		t.Fatal("登录不能解除配对")
	}
	phone := uuid.NewString()
	if err := store.CreateDevice(ctx, phone, "手机", false); err != nil {
		t.Fatal(err)
	}
	if d := get(phone); d.ServicePaired || d.UserLastLoginAt == nil {
		t.Fatal("首次用户登录不能自动配对")
	}
	if rows, err := store.List(ctx); err != nil || len(rows) != 3 {
		t.Fatalf("应能查询全部设备：%v %v", rows, err)
	}
}

func TestDeleteDevicePostgres(t *testing.T) {
	db := testutil.Postgres(t, "../../../../../migrations/00005_device.sql")
	ctx := t.Context()
	store := NewStore(db)
	for _, tc := range []struct {
		scenario string
		change   func(string) error
	}{
		{"首次登记", nil},
		{"再次登录", func(id string) error { return store.RecordLogin(ctx, id) }},
		{"已配对", func(id string) error { return store.PairExisting(ctx, id, func() error { return nil }) }},
		{"已改名", func(id string) error { return store.Rename(ctx, id, "新名称") }},
		{"配对后解绑", func(id string) error {
			if err := store.PairExisting(ctx, id, func() error { return nil }); err != nil {
				return err
			}
			return store.Unpair(ctx, id)
		}},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			id := uuid.NewString()
			if err := store.CreateDevice(ctx, id, "电脑", false); err != nil {
				t.Fatal(err)
			}
			if tc.change != nil {
				if err := tc.change(id); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				if err := store.DeleteDevice(ctx, id); err != nil {
					t.Fatal(err)
				}
			}
			_, err := store.Get(ctx, id)
			if tc.change == nil && !errors.Is(err, ErrDeviceNotFound) {
				t.Fatalf("首次登记补偿后仍有设备：%v", err)
			}
			if tc.change != nil && err != nil {
				t.Fatalf("不能删除发生后续变更的设备：%v", err)
			}
		})
	}
}
