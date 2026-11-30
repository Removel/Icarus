package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// DryRun 保留真实 GORM SQL 构建和 domain 调用，只替代事务连接，不访问外部库。
type createTestPool struct {
	gorm.ConnPool
	tx *createTestTransaction
}

func (p *createTestPool) BeginTx(context.Context, *sql.TxOptions) (gorm.ConnPool, error) {
	p.tx.begins++
	return p.tx, nil
}

type createTestTransaction struct {
	gorm.ConnPool
	begins, commits, rollbacks int
	commitError                error
}

func (tx *createTestTransaction) Commit() error   { tx.commits++; return tx.commitError }
func (tx *createTestTransaction) Rollback() error { tx.rollbacks++; return nil }

func createTestDB(t *testing.T) (*gorm.DB, *createTestTransaction) {
	t.Helper()
	db, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=unused"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	tx := &createTestTransaction{ConnPool: db.Statement.ConnPool}
	db.Statement.ConnPool = &createTestPool{ConnPool: db.Statement.ConnPool, tx: tx}
	return db, tx
}

func eventTestService(t *testing.T) (*EventCreateService, *gorm.DB, *createTestTransaction) {
	t.Helper()
	db, tx := createTestDB(t)
	// nil 基础连接使丢失调用方事务的问题直接暴露。
	return NewEventCreateService(db, memory.NewMemoryService(memory.NewMemoryRepository(nil)), event.NewEventService(event.NewEventRepository(nil))), db, tx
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
