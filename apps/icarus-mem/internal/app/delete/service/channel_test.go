package service

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
)

func TestChannelSoftAndHardDelete(t *testing.T) {
	c1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000031")
	l1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000041")

	// 软删除幂等且不触碰 memory 表
	dbSoft, txSoft := newDeleteTestDB(t)
	_ = dbSoft.Callback().Query().After("gorm:query").Register("test:csq", func(d *gorm.DB) {
		if txSoft.commits > 0 {
			return
		}
		if d.Statement.Table == "memory" {
			t.Fatal("channel 删除不得查询 memory 表")
		}
		switch dest := d.Statement.Dest.(type) {
		case *[]channel.Channel:
			*dest = []channel.Channel{{ID: c1, Status: "deleted"}}
		case *[]link.Link:
			*dest = []link.Link{{ID: l1, FromKind: "memory", FromRef: uuid.Must(uuid.NewV7()), ToKind: "channel", ToRef: c1, Category: "membership"}}
		}
	})
	_ = dbSoft.Callback().Update().After("gorm:update").Register("test:csu", func(d *gorm.DB) {
		d.RowsAffected = 1
	})
	respSoft, err := newTestChannelDeleteService(dbSoft).SoftDelete(context.Background(), []uuid.UUID{c1})
	if err != nil || txSoft.commits != 1 || len(respSoft.CascadedLinkIDs) != 1 || respSoft.CascadedLinkIDs[0] != l1 {
		t.Fatalf("channel 软删异常: resp=%+v err=%v tx=%+v", respSoft, err, txSoft)
	}

	// 硬删不触碰 memory 表
	dbCh, txCh := newDeleteTestDB(t)
	_ = dbCh.Callback().Query().After("gorm:query").Register("test:cq", func(d *gorm.DB) {
		if txCh.commits > 0 {
			return
		}
		if d.Statement.Table == "memory" {
			t.Fatal("channel 删除不得查询 memory 表")
		}
		switch dest := d.Statement.Dest.(type) {
		case *[]channel.Channel:
			*dest = []channel.Channel{{ID: c1, Status: "active"}}
		case *[]link.Link:
			*dest = []link.Link{{ID: l1, FromKind: "memory", FromRef: uuid.Must(uuid.NewV7()), ToKind: "channel", ToRef: c1, Category: "membership"}}
		}
	})
	_ = dbCh.Callback().Delete().After("gorm:delete").Register("test:cd", func(d *gorm.DB) {
		if d.Statement.Table == "memory" {
			t.Fatal("channel 删除不得删除 memory 表")
		}
		d.RowsAffected = 1
	})
	resp, err := newTestChannelDeleteService(dbCh).HardDelete(context.Background(), []uuid.UUID{c1})
	if err != nil || txCh.commits != 1 || len(resp.CascadedLinkIDs) != 1 || resp.CascadedLinkIDs[0] != l1 {
		t.Fatalf("channel 硬删异常: resp=%+v err=%v tx=%+v", resp, err, txCh)
	}

	// 缺失 ID 返回 100004 并回滚
	dbMiss, txMiss := newDeleteTestDB(t)
	_, err = newTestChannelDeleteService(dbMiss).HardDelete(context.Background(), []uuid.UUID{c1})
	code, _, _, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
	if code != apperr.CodeResourceNotFound || txMiss.rollbacks != 1 || txMiss.commits != 0 {
		t.Fatalf("channel 缺失期望 100004 + 回滚: code=%d tx=%+v err=%v", code, txMiss, err)
	}
}
