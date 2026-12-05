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
)

func TestChannelUpdateAndRestoreConflicts(t *testing.T) {
	c1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000031")
	c2 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000032")
	cOther := uuid.MustParse("019b6fc0-0000-7000-8000-000000000039")

	// 1. 恢复 deleted -> active 并改名，库中存在同名活跃 channel -> 100005 + 回滚
	dbDup, txDup := newUpdateTestDB(t)
	_ = dbDup.Callback().Query().After("gorm:query").Register("test:chdup", func(d *gorm.DB) {
		if dest, ok := d.Statement.Dest.(*[]channel.Channel); ok {
			if strings.Contains(d.Statement.SQL.String(), "name IN") {
				*dest = []channel.Channel{{ID: cOther, Name: "工作", Status: "active"}}
			} else {
				*dest = []channel.Channel{{ID: c1, Name: "旧名", Status: "deleted"}}
			}
		}
	})
	nameWork := "工作"
	statusActive := "active"
	_, err := newTestChannelUpdateService(dbDup).Update(context.Background(), []dto.ChannelUpdatePlan{
		{ID: c1, Fields: map[string]any{"name": nameWork, "status": statusActive}, Name: &nameWork, Status: &statusActive},
	})
	code, _, details, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
	det, ok := details.(*dto.UpdateError)
	if code != apperr.CodeResourceConflict || !ok || det.Outcome != "rolled_back" || txDup.rollbacks != 1 {
		t.Fatalf("重名期望 100005 + rolled_back: code=%d det=%#v tx=%+v", code, det, txDup)
	}

	// 2. 批内两项最终同为 active 且同名 -> 100005 定位 items[1].name
	dbBatchDup, txBatchDup := newUpdateTestDB(t)
	_ = dbBatchDup.Callback().Query().After("gorm:query").Register("test:chbdup", func(d *gorm.DB) {
		if dest, ok := d.Statement.Dest.(*[]channel.Channel); ok {
			if !strings.Contains(d.Statement.SQL.String(), "name IN") {
				*dest = []channel.Channel{
					{ID: c1, Name: "工作", Status: "active"},
					{ID: c2, Name: "旧工作", Status: "archived"},
				}
			}
		}
	})
	_, err = newTestChannelUpdateService(dbBatchDup).Update(context.Background(), []dto.ChannelUpdatePlan{
		{ID: c1, Fields: map[string]any{"description": "更新描述"}},
		{ID: c2, Fields: map[string]any{"name": nameWork, "status": statusActive}, Name: &nameWork, Status: &statusActive},
	})
	code, _, details, _ = apperr.Resolve(err, apperr.CodeResourceNotFound)
	det, ok = details.(*dto.UpdateError)
	if code != apperr.CodeResourceConflict || !ok || det.Issues[0].Path != "items[1].name" || txBatchDup.rollbacks != 1 {
		t.Fatalf("批内冲突期望 100005 + items[1].name: code=%d det=%#v tx=%+v", code, det, txBatchDup)
	}

	// 3. 保持 active 仅改描述（自身活跃同名不自踩冲突）-> 成功
	dbOK, txOK := newUpdateTestDB(t)
	_ = dbOK.Callback().Query().After("gorm:query").Register("test:chok", func(d *gorm.DB) {
		if dest, ok := d.Statement.Dest.(*[]channel.Channel); ok {
			*dest = []channel.Channel{{ID: c1, Name: "工作", Status: "active"}}
		}
	})
	_ = dbOK.Callback().Update().After("gorm:update").Register("test:choku", func(d *gorm.DB) { d.RowsAffected = 1 })
	resp, err := newTestChannelUpdateService(dbOK).Update(context.Background(), []dto.ChannelUpdatePlan{
		{ID: c1, Fields: map[string]any{"name": nameWork, "status": statusActive}, Name: &nameWork, Status: &statusActive},
	})
	if err != nil || txOK.commits != 1 || len(resp) != 1 {
		t.Fatalf("自身活跃同名更新失败: resp=%+v err=%v tx=%+v", resp, err, txOK)
	}

	// 4. 批内活跃名称交接与互换（模拟 PG WHERE status = 'active' 唯一索引）：
	// (a) 低 UUID (c1) deleted->active("工作") 与 高 UUID (c2) active->archived("工作")
	// (b) 互换名称 c1("A"->"B") 与 c2("B"->"A")
	cLow := uuid.MustParse("019b6fc0-0000-7000-8000-000000000030")
	cHigh := uuid.MustParse("019b6fc0-0000-7000-8000-000000000033")
	runChannelConstraintCase := func(name string, initState map[uuid.UUID]channel.Channel, plans []dto.ChannelUpdatePlan) {
		t.Helper()
		dbC, txC := newUpdateTestDB(t)
		_ = dbC.Callback().Query().After("gorm:query").Register("test:chc_"+name, func(d *gorm.DB) {
			if dest, ok := d.Statement.Dest.(*[]channel.Channel); ok {
				if strings.Contains(d.Statement.SQL.String(), "name IN") {
					var active []channel.Channel
					for _, ch := range initState {
						if ch.Status == "active" {
							active = append(active, ch)
						}
					}
					*dest = active
				} else {
					*dest = []channel.Channel{initState[cLow], initState[cHigh]}
				}
			}
		})
		_ = dbC.Callback().Update().After("gorm:update").Register("test:chcu_"+name, func(d *gorm.DB) {
			d.RowsAffected = 1
			var targetID uuid.UUID
			for _, v := range d.Statement.Vars {
				if id, ok := v.(uuid.UUID); ok {
					targetID = id
				}
			}
			cur := initState[targetID]
			if vals, ok := d.Statement.Dest.(map[string]any); ok {
				if n, ok := vals["name"].(string); ok {
					cur.Name = n
				}
				if st, ok := vals["status"].(string); ok {
					cur.Status = st
				}
			}
			if cur.Status == "active" {
				for id, other := range initState {
					if id != targetID && other.Status == "active" && other.Name == cur.Name {
						_ = d.AddError(gorm.ErrDuplicatedKey)
						return
					}
				}
			}
			initState[targetID] = cur
		})
		res, err := newTestChannelUpdateService(dbC).Update(context.Background(), plans)
		if err != nil || txC.commits != 1 || len(res) != 2 {
			t.Fatalf("%s 失败: res=%+v err=%v tx=%+v state=%+v", name, res, err, txC, initState)
		}
	}

	statusArch := "archived"
	runChannelConstraintCase("handoff", map[uuid.UUID]channel.Channel{
		cLow:  {ID: cLow, Name: "工作", Status: "deleted"},
		cHigh: {ID: cHigh, Name: "工作", Status: "active"},
	}, []dto.ChannelUpdatePlan{
		{ID: cLow, Fields: map[string]any{"status": statusActive}, Status: &statusActive},
		{ID: cHigh, Fields: map[string]any{"status": statusArch}, Status: &statusArch},
	})
	nameA, nameB := "A", "B"
	runChannelConstraintCase("swap", map[uuid.UUID]channel.Channel{
		cLow:  {ID: cLow, Name: "A", Status: "active"},
		cHigh: {ID: cHigh, Name: "B", Status: "active"},
	}, []dto.ChannelUpdatePlan{
		{ID: cLow, Fields: map[string]any{"name": nameB}, Name: &nameB},
		{ID: cHigh, Fields: map[string]any{"name": nameA}, Name: &nameA},
	})
}
