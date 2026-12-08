package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/update/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/entity"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/rule"
)

func TestMemoryUpdateEventsRulesAndEntities(t *testing.T) {
	m1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	m2 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000012")

	// 1. Event 批量更新（含恢复 deleted -> active 并读回更新后状态）
	dbEv, txEv := newUpdateTestDB(t)
	evStatus := "deleted"
	evContent := "旧事件"
	_ = dbEv.Callback().Query().After("gorm:query").Register("test:evq", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			*dest = []memory.Memory{
				{ID: m1, Kind: "event", Status: evStatus, Tier: "short"},
				{ID: m2, Kind: "event", Status: "active", Tier: "short"},
			}
		case *[]event.Event:
			*dest = []event.Event{
				{MemoryID: m1, Content: evContent},
				{MemoryID: m2, Content: "事件2"},
			}
		}
	})
	_ = dbEv.Callback().Update().After("gorm:update").Register("test:evu", func(d *gorm.DB) {
		d.RowsAffected = 1
		if d.Statement.Table == "memory" {
			evStatus = "active"
		} else if d.Statement.Table == "event" {
			evContent = "新事件"
		}
	})
	respEv, err := newTestMemoryUpdateService(dbEv).UpdateEvents(context.Background(), []dto.EventUpdatePlan{
		{ID: m1, MemoryFields: map[string]any{"status": "active"}, DetailFields: map[string]any{"content": "新事件"}},
		{ID: m2, MemoryFields: map[string]any{"importance": float32(0.8)}, DetailFields: map[string]any{}},
	})
	if err != nil || txEv.commits != 1 || len(respEv) != 2 || respEv[0].Memory.Status != "active" || respEv[0].Event.Content != "新事件" {
		t.Fatalf("event 批量更新失败: resp=%+v err=%v tx=%+v", respEv, err, txEv)
	}

	// 2. Kind 不匹配 -> 200003 且整批回滚
	dbMismatch, txMismatch := newUpdateTestDB(t)
	_ = dbMismatch.Callback().Query().After("gorm:query").Register("test:mm", func(d *gorm.DB) {
		if dest, ok := d.Statement.Dest.(*[]memory.Memory); ok {
			*dest = []memory.Memory{{ID: m1, Kind: "knowledge", Status: "active"}}
		}
	})
	_, err = newTestMemoryUpdateService(dbMismatch).UpdateRules(context.Background(), []dto.RuleUpdatePlan{
		{ID: m1, MemoryFields: map[string]any{}, DetailFields: map[string]any{"content": "新规"}},
	})
	code, _, details, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
	det, ok := details.(*dto.UpdateError)
	if code != apperr.CodeMemoryKindMismatch || !ok || det.Outcome != "rolled_back" || txMismatch.rollbacks != 1 || txMismatch.commits != 0 {
		t.Fatalf("kind 不匹配期望 200003 + rolled_back: code=%d det=%#v tx=%+v", code, det, txMismatch)
	}

	// 3. Entity node_type 事务内隔离校验：对 attribute 传 name 返回 100001 且回滚
	dbEnt, txEnt := newUpdateTestDB(t)
	_ = dbEnt.Callback().Query().After("gorm:query").Register("test:entq", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			*dest = []memory.Memory{{ID: m1, Kind: "entity", Status: "active"}}
		case *[]entity.Entity:
			attrVal := datatypes.JSON(`"v1"`)
			key := "role"
			*dest = []entity.Entity{{MemoryID: m1, NodeType: "attribute", AttrKey: &key, AttrValue: attrVal}}
		}
	})
	_, err = newTestMemoryUpdateService(dbEnt).UpdateEntities(context.Background(), []dto.EntityUpdatePlan{
		{ID: m1, MemoryFields: map[string]any{}, DetailFields: map[string]any{"name": "非法改名"}},
	})
	code, _, details, _ = apperr.Resolve(err, apperr.CodeMemoryNotFound)
	if code != apperr.CodeInvalidArgument || txEnt.rollbacks != 1 || txEnt.commits != 0 {
		t.Fatalf("attribute 传 name 期望 100001 + 回滚: code=%d details=%#v tx=%+v", code, details, txEnt)
	}

	// 4. Entity 成功更新（node_type=entity 改 name）
	dbEntOK, txEntOK := newUpdateTestDB(t)
	entName := "旧名字"
	entType := "person"
	_ = dbEntOK.Callback().Query().After("gorm:query").Register("test:entokq", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			*dest = []memory.Memory{{ID: m1, Kind: "entity", Status: "active"}}
		case *[]entity.Entity:
			*dest = []entity.Entity{{MemoryID: m1, NodeType: "entity", EntityType: &entType, Name: &entName}}
		case *entity.Entity:
			*dest = entity.Entity{MemoryID: m1, NodeType: "entity", EntityType: &entType, Name: &entName}
		}
	})
	_ = dbEntOK.Callback().Update().After("gorm:update").Register("test:entoku", func(d *gorm.DB) {
		d.RowsAffected = 1
		entName = "新名字"
	})
	respEntOK, err := newTestMemoryUpdateService(dbEntOK).UpdateEntities(context.Background(), []dto.EntityUpdatePlan{
		{ID: m1, MemoryFields: map[string]any{}, DetailFields: map[string]any{"name": "新名字"}},
	})
	if err != nil || txEntOK.commits != 1 || len(respEntOK) != 1 || *respEntOK[0].Entity.Name != "新名字" {
		t.Fatalf("entity 成功更新失败: resp=%+v err=%v tx=%+v", respEntOK, err, txEntOK)
	}

	// 5. Rule 缺失 ID -> 200001
	dbMiss, txMiss := newUpdateTestDB(t)
	_, err = newTestMemoryUpdateService(dbMiss).UpdateRules(context.Background(), []dto.RuleUpdatePlan{
		{ID: m1, MemoryFields: map[string]any{"status": "archived"}, DetailFields: map[string]any{}},
	})
	code, _, _, _ = apperr.Resolve(err, apperr.CodeMemoryNotFound)
	if code != apperr.CodeMemoryNotFound || txMiss.rollbacks != 1 || !strings.Contains(rule.NewRuleResponse(rule.Rule{}).Content, "") {
		t.Fatalf("缺失 rule 期望 200001 + 回滚: code=%d tx=%+v", code, txMiss)
	}
}

func TestMemoryUpdateServiceGraphFailureAfterCommit(t *testing.T) {
	db, tx := newUpdateTestDB(t)
	id := uuid.Must(uuid.NewV7())
	content := "旧内容"
	if err := db.Callback().Query().After("gorm:query").Register("test:graph_read", func(d *gorm.DB) {
		switch v := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			*v = []memory.Memory{{ID: id, Kind: "event", Status: "archived"}}
		case *[]event.Event:
			*v = []event.Event{{MemoryID: id, Content: content}}
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Update().After("gorm:update").Register("test:graph_update", func(d *gorm.DB) {
		d.RowsAffected = 1
		content = "新内容"
	}); err != nil {
		t.Fatal(err)
	}
	g := &testGraphWriter{err: errors.New("lost graph reply"), exec: func(_ string, p map[string]any) {
		if tx.commits != 1 {
			t.Fatal("更新尚未提交就写图")
		}
		props := p["props"].(map[string]any)
		if props["content"] != "新内容" || props["status"] != "archived" || props["time_text"] != nil {
			t.Fatalf("应写最终主副表并清空可空值: %v", props)
		}
	}}
	svc := newTestMemoryUpdateService(db)
	svc.graph = g
	_, err := svc.UpdateEvents(context.Background(), []dto.EventUpdatePlan{{ID: id, DetailFields: map[string]any{"content": "新内容"}}})
	code, _, details, _ := apperr.Resolve(err, 100004)
	result, ok := details.(*apperr.WriteResultDetails)
	if code != apperr.CodeGraphStoreError || !ok || result.PGOutcome != "committed" || tx.rollbacks != 0 || g.calls != 1 {
		t.Fatalf("图失败不得重试或回滚 PG: %v %+v", err, tx)
	}
}

func TestMemoryUpdateServiceDomainPartialWrite(t *testing.T) {
	db, tx := newUpdateTestDB(t)
	id := uuid.Must(uuid.NewV7())
	count := int32(0)
	if err := db.Callback().Query().After("gorm:query").Register("test:direct_state", func(d *gorm.DB) {
		if v, ok := d.Statement.Dest.(*[]memory.Memory); ok {
			*v = []memory.Memory{{ID: id, Kind: "event", Status: "active", UseCount: count}}
		}
	}); err != nil {
		t.Fatal(err)
	}
	g := &testGraphWriter{}
	svc := newTestMemoryUpdateService(db)
	svc.graph = g
	err := svc.RunDomainMemoryWrite(context.Background(), func() []uuid.UUID { return []uuid.UUID{id} }, func() error {
		count = 1
		return gorm.ErrRecordNotFound
	})
	code, _, details, _ := apperr.Resolve(err, 200001)
	result, ok := details.(*apperr.WriteResultDetails)
	if code != apperr.CodeMemoryNotFound || !ok || result.PGOutcome != "partial" || g.calls != 1 || tx.begins != 0 {
		t.Fatalf("单表部分成功必须同步且保留非零码，不新增事务: %v %+v calls=%d", err, tx, g.calls)
	}
}

func TestMemoryUpdateServiceDomainFailureWithoutChanges(t *testing.T) {
	db, _ := newUpdateTestDB(t)
	g := &testGraphWriter{}
	svc := newTestMemoryUpdateService(db)
	svc.graph = g
	err := svc.RunDomainMemoryWrite(context.Background(), func() []uuid.UUID { return nil }, func() error { return gorm.ErrInvalidData })
	if err == nil || g.calls != 0 {
		t.Fatalf("没有确认变化不得写图: %v calls=%d", err, g.calls)
	}
}
