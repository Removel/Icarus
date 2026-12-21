package service

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
)

func TestLinkSoftAndHardDelete(t *testing.T) {
	l1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000041")

	// Link 缺失 ID 返回 100004
	dbLink, txLink := newDeleteTestDB(t)
	_, err := newTestLinkDeleteService(dbLink).SoftDelete(context.Background(), []uuid.UUID{l1})
	code, _, _, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
	if code != apperr.CodeResourceNotFound || txLink.rollbacks != 1 || txLink.commits != 0 {
		t.Fatalf("link 缺失期望 100004 + 回滚: code=%d tx=%+v err=%v", code, txLink, err)
	}

	// Link 软删成功且 CascadedLinkIDs / BrokenEvolutionLinks 为空数组
	dbLinkOK, txLinkOK := newDeleteTestDB(t)
	_ = dbLinkOK.Callback().Query().After("gorm:query").Register("test:lq", func(d *gorm.DB) {
		if txLinkOK.commits > 0 {
			return
		}
		if dest, ok := d.Statement.Dest.(*[]link.Link); ok {
			*dest = []link.Link{{ID: l1, Status: "active"}}
		}
	})
	_ = dbLinkOK.Callback().Update().After("gorm:update").Register("test:lu", func(d *gorm.DB) {
		d.RowsAffected = 1
	})
	respLink, err := newTestLinkDeleteService(dbLinkOK).SoftDelete(context.Background(), []uuid.UUID{l1})
	if err != nil || txLinkOK.commits != 1 || respLink.CascadedLinkIDs == nil || len(respLink.CascadedLinkIDs) != 0 || respLink.BrokenEvolutionLinks == nil || len(respLink.BrokenEvolutionLinks) != 0 {
		t.Fatalf("link 软删异常: resp=%+v err=%v tx=%+v", respLink, err, txLinkOK)
	}

	// Link 硬删成功
	dbLinkHard, txLinkHard := newDeleteTestDB(t)
	_ = dbLinkHard.Callback().Query().After("gorm:query").Register("test:lhq", func(d *gorm.DB) {
		if txLinkHard.commits > 0 {
			return
		}
		if dest, ok := d.Statement.Dest.(*[]link.Link); ok {
			*dest = []link.Link{{ID: l1, Status: "deleted"}}
		}
	})
	_ = dbLinkHard.Callback().Delete().After("gorm:delete").Register("test:lhd", func(d *gorm.DB) {
		d.RowsAffected = 1
	})
	respHard, err := newTestLinkDeleteService(dbLinkHard).HardDelete(context.Background(), []uuid.UUID{l1})
	if err != nil || txLinkHard.commits != 1 || len(respHard.DeletedIDs) != 1 || respHard.DeletedIDs[0] != l1 {
		t.Fatalf("link 硬删异常: resp=%+v err=%v tx=%+v", respHard, err, txLinkHard)
	}
}
