package service

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/update/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

func TestLinkUpdateRestoreEndpointsAndDeduplication(t *testing.T) {
	l1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000041")
	lOther := uuid.MustParse("019b6fc0-0000-7000-8000-000000000049")
	m1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	c1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000031")
	statusActive := "active"

	// 1. 保持 active 且仅改 description / 传 status=active 时不被自身五元组误判冲突
	dbSelf, txSelf := newUpdateTestDB(t)
	_ = dbSelf.Callback().Query().After("gorm:query").Register("test:lqself", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			*dest = []memory.Memory{{ID: m1, Kind: "event", Status: "active"}}
		case *[]channel.Channel:
			*dest = []channel.Channel{{ID: c1, Status: "active"}}
		case *[]link.Link:
			*dest = []link.Link{{ID: l1, FromKind: "memory", FromRef: m1, ToKind: "channel", ToRef: c1, Category: "membership", Status: "active"}}
		}
	})
	_ = dbSelf.Callback().Update().After("gorm:update").Register("test:luself", func(d *gorm.DB) { d.RowsAffected = 1 })
	resp, err := newTestLinkUpdateService(dbSelf).Update(context.Background(), []dto.LinkUpdatePlan{
		{ID: l1, Fields: map[string]any{"description": "更新说明", "status": statusActive}, Status: &statusActive},
	})
	if err != nil || txSelf.commits != 1 || len(resp) != 1 {
		t.Fatalf("自身五元组不应判冲突: resp=%+v err=%v tx=%+v", resp, err, txSelf)
	}

	// 2. 从 deleted 恢复 active，发现另一条活跃同五元组 link -> 100005 + 回滚
	dbDup, txDup := newUpdateTestDB(t)
	_ = dbDup.Callback().Query().After("gorm:query").Register("test:lqdup", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			*dest = []memory.Memory{{ID: m1, Kind: "event", Status: "active"}}
		case *[]channel.Channel:
			*dest = []channel.Channel{{ID: c1, Status: "active"}}
		case *[]link.Link:
			if strings.Contains(d.Statement.SQL.String(), "from_kind =") {
				*dest = []link.Link{{ID: lOther, FromKind: "memory", FromRef: m1, ToKind: "channel", ToRef: c1, Category: "membership", Status: "active"}}
			} else {
				*dest = []link.Link{{ID: l1, FromKind: "memory", FromRef: m1, ToKind: "channel", ToRef: c1, Category: "membership", Status: "deleted"}}
			}
		}
	})
	_, err = newTestLinkUpdateService(dbDup).Update(context.Background(), []dto.LinkUpdatePlan{
		{ID: l1, Fields: map[string]any{"status": statusActive}, Status: &statusActive},
	})
	code, _, _, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
	if code != apperr.CodeResourceConflict || txDup.rollbacks != 1 {
		t.Fatalf("重边恢复期望 100005 + 回滚: code=%d tx=%+v", code, txDup)
	}

	// 3. 从 deleted 恢复 active，但 memory 端点非 active（存在但为 archived/deleted）-> 200002，且严格保持 memory -> channel -> link 锁序
	dbInact, txInact := newUpdateTestDB(t)
	var queryOrder []string
	_ = dbInact.Callback().Query().After("gorm:query").Register("test:lqinact", func(d *gorm.DB) {
		if d.Statement.ConnPool == txInact {
			queryOrder = append(queryOrder, d.Statement.Table)
		}
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			if strings.Contains(d.Statement.SQL.String(), "status =") {
				*dest = nil // 非 active
			} else {
				*dest = []memory.Memory{{ID: m1, Status: "deleted"}}
			}
		case *[]channel.Channel:
			*dest = []channel.Channel{{ID: c1, Status: "active"}}
		case *[]link.Link:
			if strings.Contains(d.Statement.SQL.String(), "id IN") {
				*dest = []link.Link{{ID: l1, FromKind: "memory", FromRef: m1, ToKind: "channel", ToRef: c1, Category: "membership", Status: "deleted"}}
			}
		}
	})
	_, err = newTestLinkUpdateService(dbInact).Update(context.Background(), []dto.LinkUpdatePlan{
		{ID: l1, Fields: map[string]any{"status": statusActive}, Status: &statusActive},
	})
	code, _, _, _ = apperr.Resolve(err, apperr.CodeResourceNotFound)
	if code != apperr.CodeMemoryStateConflict || txInact.rollbacks != 1 {
		t.Fatalf("端点非活跃恢复期望 200002 + 回滚: code=%d tx=%+v", code, txInact)
	}
	for i, tbl := range queryOrder {
		if tbl == "link" {
			for j := i + 1; j < len(queryOrder); j++ {
				if queryOrder[j] == "memory" || queryOrder[j] == "channel" {
					t.Fatalf("违反全局锁序 (link 后禁止再锁 memory/channel): order=%v", queryOrder)
				}
			}
		}
	}

	// 4. 批内活跃五元组交接：低 UUID (l1) deleted->active 与 高 UUID (l2) active->archived 必须在释放后激活
	lLow := uuid.MustParse("019b6fc0-0000-7000-8000-000000000040")
	lHigh := uuid.MustParse("019b6fc0-0000-7000-8000-000000000042")
	dbHandoff, txHandoff := newUpdateTestDB(t)
	linkState := map[uuid.UUID]string{lLow: "deleted", lHigh: "active"}
	_ = dbHandoff.Callback().Query().After("gorm:query").Register("test:lhq", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			*dest = []memory.Memory{{ID: m1, Kind: "event", Status: "active"}}
		case *[]channel.Channel:
			*dest = []channel.Channel{{ID: c1, Status: "active"}}
		case *[]link.Link:
			if strings.Contains(d.Statement.SQL.String(), "from_kind =") {
				if linkState[lHigh] == "active" {
					*dest = []link.Link{{ID: lHigh, FromKind: "memory", FromRef: m1, ToKind: "channel", ToRef: c1, Category: "membership", Status: "active"}}
				}
			} else {
				*dest = []link.Link{
					{ID: lLow, FromKind: "memory", FromRef: m1, ToKind: "channel", ToRef: c1, Category: "membership", Status: linkState[lLow]},
					{ID: lHigh, FromKind: "memory", FromRef: m1, ToKind: "channel", ToRef: c1, Category: "membership", Status: linkState[lHigh]},
				}
			}
		}
	})
	_ = dbHandoff.Callback().Update().After("gorm:update").Register("test:lhu", func(d *gorm.DB) {
		d.RowsAffected = 1
		var targetID uuid.UUID
		for _, v := range d.Statement.Vars {
			if id, ok := v.(uuid.UUID); ok {
				targetID = id
			}
		}
		if vals, ok := d.Statement.Dest.(map[string]any); ok {
			if st, ok := vals["status"].(string); ok {
				if st == "active" {
					for id, cur := range linkState {
						if id != targetID && cur == "active" {
							_ = d.AddError(gorm.ErrDuplicatedKey)
							return
						}
					}
				}
				linkState[targetID] = st
			}
		}
	})
	statusArchived := "archived"
	respHandoff, err := newTestLinkUpdateService(dbHandoff).Update(context.Background(), []dto.LinkUpdatePlan{
		{ID: lLow, Fields: map[string]any{"status": statusActive}, Status: &statusActive},
		{ID: lHigh, Fields: map[string]any{"status": statusArchived}, Status: &statusArchived},
	})
	if err != nil || txHandoff.commits != 1 || len(respHandoff) != 2 || linkState[lLow] != "active" || linkState[lHigh] != "archived" {
		t.Fatalf("批内活跃五元组交接失败: resp=%+v state=%v err=%v tx=%+v", respHandoff, linkState, err, txHandoff)
	}
}
