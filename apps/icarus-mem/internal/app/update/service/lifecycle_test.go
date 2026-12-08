package service

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/update/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

func TestRecordUsagePromotionAndGuards(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	mEvMid := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	mEvLong := uuid.MustParse("019b6fc0-0000-7000-8000-000000000012")
	mEvLowImp := uuid.MustParse("019b6fc0-0000-7000-8000-000000000013")
	mRule := uuid.MustParse("019b6fc0-0000-7000-8000-000000000014")
	d14 := float32(14)
	d30 := float32(30)

	// 1. 正常使用反馈 + 晋升（保留有限 decay_days，不设为 nil）
	db, tx := newUpdateTestDB(t)
	_ = db.Callback().Query().After("gorm:query").Register("test:uq", func(d *gorm.DB) {
		if dest, ok := d.Statement.Dest.(*[]memory.Memory); ok {
			*dest = []memory.Memory{
				{ID: mEvMid, Kind: "event", Status: "active", Tier: "short", Importance: 0.4, UseCount: 2, DecayDays: &d14},
				{ID: mEvLong, Kind: "event", Status: "active", Tier: "mid", Importance: 0.7, UseCount: 7, DecayDays: &d30},
				{ID: mEvLowImp, Kind: "event", Status: "active", Tier: "mid", Importance: 0.3, UseCount: 8, DecayDays: &d30},
				{ID: mRule, Kind: "rule", Status: "active", Tier: "long", Importance: 0.9, UseCount: 10, DecayDays: nil},
			}
		}
	})
	_ = db.Callback().Update().After("gorm:update").Register("test:uu", func(d *gorm.DB) { d.RowsAffected = 1 })

	resp, err := newTestLifecycleService(db).RecordUsage(context.Background(), []uuid.UUID{mEvMid, mEvLong, mEvLowImp, mRule}, now)
	if err != nil || tx.commits != 1 || len(resp.Items) != 4 {
		t.Fatalf("RecordUsage 失败: resp=%+v err=%v tx=%+v", resp, err, tx)
	}
	if resp.Items[0].Tier != "mid" || !resp.Items[0].Promoted || resp.Items[0].DecayDays == nil || *resp.Items[0].DecayDays != 30 {
		t.Fatalf("event 满 3 次应升 mid 且 decay_days=30: %+v", resp.Items[0])
	}
	if resp.Items[1].Tier != "long" || !resp.Items[1].Promoted || resp.Items[1].DecayDays == nil || *resp.Items[1].DecayDays != 90 {
		t.Fatalf("event 满 8 次且 importance>=0.6 应升 long 且保留有限 decay_days=90: %+v", resp.Items[1])
	}
	if resp.Items[2].Tier != "mid" || resp.Items[2].Promoted {
		t.Fatalf("importance<0.6 不应升 long: %+v", resp.Items[2])
	}
	if resp.Items[3].UseCount != 11 || resp.Items[3].Tier != "long" || resp.Items[3].Promoted {
		t.Fatalf("rule 应仅递增 use_count: %+v", resp.Items[3])
	}

	// 2. 命中非 active 记忆 -> 200002 + 回滚
	dbInact, txInact := newUpdateTestDB(t)
	_ = dbInact.Callback().Query().After("gorm:query").Register("test:uqi", func(d *gorm.DB) {
		if dest, ok := d.Statement.Dest.(*[]memory.Memory); ok {
			*dest = []memory.Memory{{ID: mEvMid, Kind: "event", Status: "archived", Tier: "short"}}
		}
	})
	_, err = newTestLifecycleService(dbInact).RecordUsage(context.Background(), []uuid.UUID{mEvMid}, now)
	code, _, _, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
	if code != apperr.CodeMemoryStateConflict || txInact.rollbacks != 1 {
		t.Fatalf("非 active 期望 200002 + 回滚: code=%d tx=%+v", code, txInact)
	}
}

func TestMaintainDemoteArchiveAndDryRun(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	mDemote := uuid.MustParse("019b6fc0-0000-7000-8000-000000000021")
	mArchive := uuid.MustParse("019b6fc0-0000-7000-8000-000000000022")
	mKeep := uuid.MustParse("019b6fc0-0000-7000-8000-000000000023")
	d90 := float32(90)
	d14 := float32(14)

	// Base(event, 0.5, 0.8) = 0.2; Boost(0) = 1.0
	// - mDemote: 60天前使用，decay_days=90 -> Decay≈0.63 -> Score≈0.126 (<0.25 且 >=0.10) -> long 降 mid
	// - mArchive: 90天前使用，decay_days=14 -> Decay≈0.011 -> Score<0.10 -> archived
	// - mKeep: 1天前使用，decay_days=90 -> Score≈0.198 (当前 mid，不低于 0.10) -> 保持
	t60 := now.Add(-60 * 24 * time.Hour)
	t90 := now.Add(-90 * 24 * time.Hour)
	t1 := now.Add(-24 * time.Hour)

	candidates := []memory.Memory{
		{ID: mDemote, Kind: "event", Status: "active", Tier: "long", Importance: 0.5, SourceTrust: 0.8, DecayDays: &d90, LastUsedAt: &t60},
		{ID: mArchive, Kind: "event", Status: "active", Tier: "mid", Importance: 0.5, SourceTrust: 0.8, DecayDays: &d14, LastUsedAt: &t90},
		{ID: mKeep, Kind: "event", Status: "active", Tier: "mid", Importance: 0.5, SourceTrust: 0.8, DecayDays: &d90, LastUsedAt: &t1},
	}

	// 1. dry_run=true -> 仅预览，回滚只读事务且不执行 UPDATE
	dbDry, txDry := newUpdateTestDB(t)
	_ = dbDry.Callback().Query().After("gorm:query").Register("test:mdryq", func(d *gorm.DB) {
		if dest, ok := d.Statement.Dest.(*[]memory.Memory); ok {
			*dest = candidates
		}
	})
	_ = dbDry.Callback().Update().After("gorm:update").Register("test:mdryu", func(d *gorm.DB) {
		t.Fatal("dry_run=true 不得写入更新")
	})
	respDry, err := newTestLifecycleService(dbDry).Maintain(context.Background(), dto.MaintainRequest{Limit: 100, DryRun: true}, now)
	if err != nil || !respDry.DryRun || respDry.Evaluated != 3 || len(respDry.Demoted) != 1 || len(respDry.Archived) != 1 || txDry.rollbacks != 1 || txDry.commits != 0 {
		t.Fatalf("dry_run 预览异常: resp=%+v err=%v tx=%+v", respDry, err, txDry)
	}

	// 2. dry_run=false -> 提交更新
	dbReal, txReal := newUpdateTestDB(t)
	_ = dbReal.Callback().Query().After("gorm:query").Register("test:mrealq", func(d *gorm.DB) {
		if dest, ok := d.Statement.Dest.(*[]memory.Memory); ok {
			*dest = candidates
		}
	})
	_ = dbReal.Callback().Update().After("gorm:update").Register("test:mrealu", func(d *gorm.DB) { d.RowsAffected = 1 })
	respReal, err := newTestLifecycleService(dbReal).Maintain(context.Background(), dto.MaintainRequest{Limit: 100, DryRun: false}, now)
	if err != nil || respReal.DryRun || txReal.commits != 1 || len(respReal.Demoted) != 1 || respReal.Demoted[0].ToTier != "mid" || len(respReal.Archived) != 1 {
		t.Fatalf("maintain 提交异常: resp=%+v err=%v tx=%+v", respReal, err, txReal)
	}

	// 3. 指定 ids 存在缺失 -> 200001；存在但无 decay_days -> 安全跳过不报错
	mRule := uuid.MustParse("019b6fc0-0000-7000-8000-000000000029")
	dbIDs, txIDs := newUpdateTestDB(t)
	_ = dbIDs.Callback().Query().After("gorm:query").Register("test:midsq", func(d *gorm.DB) {
		if dest, ok := d.Statement.Dest.(*[]memory.Memory); ok {
			*dest = []memory.Memory{{ID: mRule, Kind: "rule", Status: "active", Tier: "long", DecayDays: nil}}
		}
	})
	respRule, err := newTestLifecycleService(dbIDs).Maintain(context.Background(), dto.MaintainRequest{IDs: []uuid.UUID{mRule}}, now)
	if err != nil || respRule.Evaluated != 0 || txIDs.commits != 1 {
		t.Fatalf("无半衰期记忆指定维护应安全跳过: resp=%+v err=%v tx=%+v", respRule, err, txIDs)
	}

	dbMiss, txMiss := newUpdateTestDB(t)
	_, err = newTestLifecycleService(dbMiss).Maintain(context.Background(), dto.MaintainRequest{IDs: []uuid.UUID{mDemote}}, now)
	code, _, _, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
	if code != apperr.CodeMemoryNotFound || txMiss.rollbacks != 1 {
		t.Fatalf("指定缺失 ID 期望 200001 + 回滚: code=%d tx=%+v", code, txMiss)
	}
}

func TestMaintainDryRunSkipsGraph(t *testing.T) {
	db, _ := newUpdateTestDB(t)
	g := &testGraphWriter{}
	svc := newTestLifecycleService(db)
	svc.graph = g
	if _, err := svc.Maintain(context.Background(), dto.MaintainRequest{Limit: 10, DryRun: true}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if g.calls != 0 {
		t.Fatal("dry-run 不得写图")
	}
}
