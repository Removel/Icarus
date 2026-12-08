package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

func eventTestService(t *testing.T) (*EventCreateService, *gorm.DB, *createTestTransaction) {
	t.Helper()
	db, tx := createTestDB(t)
	// nil 基础连接使丢失调用方事务的问题直接暴露。
	return NewEventCreateService(db, memory.NewMemoryService(memory.NewMemoryRepository(nil)), event.NewEventService(event.NewEventRepository(nil)), new(testGraphWriter), 5000000000, testEmbedder{}), db, tx
}

func eventTestRequest() dto.EventCreateRequest {
	importance, trust := float32(0), float32(1)
	return dto.EventCreateRequest{Content: "完整事件", Importance: &importance, SourceTrust: &trust, Source: "conversation", DecayDays: json.RawMessage("null")}
}

func TestEventCreateServiceWrites(t *testing.T) {
	for _, batch := range []bool{false, true} {
		svc, db, tx := eventTestService(t)
		writes := 0
		if err := db.Callback().Create().After("gorm:create").Register("test:transaction", func(db *gorm.DB) {
			if db.Statement.ConnPool != tx {
				t.Fatal("主副表没有复用同一个事务")
			}
			writes++
		}); err != nil {
			t.Fatal(err)
		}
		var results []dto.EventCreateResponse
		if batch {
			var err error
			results, err = svc.CreateEventBatch(context.Background(), []dto.EventCreateRequest{eventTestRequest(), eventTestRequest()})
			if err != nil {
				t.Fatal(err)
			}
		} else {
			result, err := svc.CreateEvent(context.Background(), eventTestRequest())
			if err != nil {
				t.Fatal(err)
			}
			results = []dto.EventCreateResponse{*result}
		}
		for _, result := range results {
			if result.Memory.Embedding == nil || result.Memory.Embedding.Slice()[0] != 1 {
				t.Fatalf("创建未保存后端向量: %+v", result.Memory)
			}
			if result.Memory.ID.Version() != 7 || result.Event.MemoryID != result.Memory.ID || result.Memory.Tier != "short" {
				t.Fatalf("主副表身份或类型策略错误: %+v", result)
			}
		}
		if len(results) == 2 && results[0].Memory.ID == results[1].Memory.ID {
			t.Fatal("批次中不同事件必须有不同身份")
		}
		if writes != len(results)*2 || tx.begins != 1 || tx.commits != 1 || tx.rollbacks != 0 {
			t.Fatalf("双写或事务生命周期错误: writes=%d, tx=%+v", writes, tx)
		}
	}
}

func TestCreateEmbeddingFailureNotApplied(t *testing.T) {
	svc, _, tx := eventTestService(t)
	svc.embedder = embedFunc(func(context.Context, []string) ([][]float32, error) {
		return nil, apperr.New(apperr.CodeServiceUnavailable, "生成失败", nil)
	})
	_, err := svc.CreateEventBatch(context.Background(), []dto.EventCreateRequest{eventTestRequest(), eventTestRequest()})
	var failure *dto.CreateError
	if err == nil || tx.begins != 0 || !errors.As(err, &failure) || failure.Stage != "embedding" || failure.Outcome != "not_applied" {
		t.Fatalf("生成失败不得落库: %v tx=%+v", err, tx)
	}
}

func TestEventCreateServiceBatchFailure(t *testing.T) {
	svc, db, tx := eventTestService(t)
	storageError := errors.New("private database details")
	events := 0
	if err := db.Callback().Create().Before("gorm:create").Register("test:failure", func(db *gorm.DB) {
		if db.Statement.Table == "event" {
			events++
			if events == 2 {
				db.AddError(storageError)
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	results, err := svc.CreateEventBatch(context.Background(), []dto.EventCreateRequest{eventTestRequest(), eventTestRequest()})
	var failure *dto.EventCreateError
	if results != nil || !errors.Is(err, storageError) || !errors.As(err, &failure) || failure.Stage != "write_event" || failure.Outcome != "rolled_back" || failure.Issues[0].Index == nil || *failure.Issues[0].Index != 1 || tx.rollbacks != 1 || tx.commits != 0 {
		t.Fatalf("失败必须定位第二条副表并回滚整批: result=%v, error=%#v, tx=%+v", results, err, tx)
	}
}

func TestEventCreateServicePreflightAndCommit(t *testing.T) {
	svc, _, tx := eventTestService(t)
	bad := eventTestRequest()
	bad.Content = " "
	if _, err := svc.CreateEventBatch(context.Background(), []dto.EventCreateRequest{eventTestRequest(), bad}); err == nil || tx.begins != 0 {
		t.Fatalf("预检查失败不应开启写入事务: %v, %+v", err, tx)
	}
	tx.commitError = errors.New("commit connection lost")
	result, err := svc.CreateEvent(context.Background(), eventTestRequest())
	var failure *dto.EventCreateError
	if result != nil || !errors.As(err, &failure) || failure.Stage != "commit" || failure.Outcome != "unknown" || len(failure.IDs) != 1 {
		t.Fatalf("提交断连不能谎报已回滚，需要返回待核对的身份: %#v", err)
	}
}

func TestEventCreateServiceGraphResultAfterCommit(t *testing.T) {
	for _, failGraph := range []bool{false, true} {
		db, tx := createTestDB(t)
		var m memory.Memory
		var e event.Event
		if err := db.Callback().Create().After("gorm:create").Register("test:store_graph", func(d *gorm.DB) {
			switch v := d.Statement.Dest.(type) {
			case *memory.Memory:
				m = *v
			case *event.Event:
				e = *v
			}
		}); err != nil {
			t.Fatal(err)
		}
		if err := db.Callback().Query().After("gorm:query").Register("test:load_graph", func(d *gorm.DB) {
			switch v := d.Statement.Dest.(type) {
			case *[]memory.Memory:
				*v = []memory.Memory{m}
			case *[]event.Event:
				*v = []event.Event{e}
			}
		}); err != nil {
			t.Fatal(err)
		}
		g := &testGraphWriter{exec: func(q string, p map[string]any) {
			if tx.commits != 1 {
				t.Fatal("图写必须晚于 PG 提交")
			}
			if !strings.Contains(q, "MERGE") || !strings.Contains(q, "SET n +=") {
				t.Fatalf("应按 ID 合并，并保留显式字段清空能力: %s", q)
			}
			props := p["props"].(map[string]any)
			if props["content"] != "完整事件" || props["kind"] != "event" || props["status"] != "active" {
				t.Fatalf("主副表投影缺失: %v", props)
			}
		}}
		if failGraph {
			g.err = errors.New("private graph address")
		}
		svc := NewEventCreateService(db, memory.NewMemoryService(memory.NewMemoryRepository(db)), event.NewEventService(event.NewEventRepository(db)), g, 5*time.Second, testEmbedder{})
		_, err := svc.CreateEvent(context.Background(), eventTestRequest())
		if g.calls != 1 || tx.rollbacks != 0 {
			t.Fatalf("业务不得重试或回滚已提交 PG: calls=%d tx=%+v", g.calls, tx)
		}
		if failGraph {
			code, _, details, _ := apperr.Resolve(err, 100004)
			result, ok := details.(*apperr.WriteResultDetails)
			if code != apperr.CodeGraphStoreError || !ok || result.PGOutcome != "committed" {
				t.Fatalf("图错误反馈不实: %v", err)
			}
		} else if err != nil {
			t.Fatal(err)
		}
	}
}

func TestEventCreateServiceCommitUnknownSkipsGraph(t *testing.T) {
	db, tx := createTestDB(t)
	tx.commitError = errors.New("lost commit reply")
	g := &testGraphWriter{}
	svc := NewEventCreateService(db, memory.NewMemoryService(memory.NewMemoryRepository(db)), event.NewEventService(event.NewEventRepository(db)), g, time.Second, testEmbedder{})
	if _, err := svc.CreateEvent(context.Background(), eventTestRequest()); err == nil || g.calls != 0 {
		t.Fatalf("Commit unknown 不得写图: %v calls=%d", err, g.calls)
	}
}
