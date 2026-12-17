package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/entity"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/rule"
)

func newRecordTestService(db *gorm.DB) *RecordCreateService {
	return NewRecordCreateService(
		db,
		memory.NewMemoryService(memory.NewMemoryRepository(nil)),
		channel.NewChannelService(channel.NewChannelRepository(nil)),
		event.NewEventService(event.NewEventRepository(nil)),
		rule.NewRuleService(rule.NewRuleRepository(nil)),
		entity.NewEntityService(entity.NewEntityRepository(nil)),
		link.NewLinkService(link.NewLinkRepository(nil)),
		new(testGraphWriter), 5000000000, testEmbedder{})
}

func TestRecordCreateServiceMixedSuccessAndPureLinks(t *testing.T) {
	chID := uuid.MustParse("019b6fc0-0000-7000-8000-000000000001")
	existingEvtID := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	existingEntID := uuid.MustParse("019b6fc0-0000-7000-8000-000000000012")

	t.Run("mixed create with backward ref and existing attribute endpoint", func(t *testing.T) {
		db, tx := createTestDB(t)
		svc := newRecordTestService(db)

		var queryTables []string
		if err := db.Callback().Query().After("gorm:query").Register("test:record_queries", func(db *gorm.DB) {
			if tx.commits > 0 {
				if db.Statement.ConnPool == tx {
					t.Fatal("写后读取不得复用已提交事务")
				}
				return
			}
			if db.Statement.ConnPool != tx {
				t.Fatal("事务内查询必须复用同一事务")
			}
			queryTables = append(queryTables, db.Statement.Table)
			switch dest := db.Statement.Dest.(type) {
			case *[]memory.Memory:
				*dest = []memory.Memory{
					{ID: existingEvtID, Kind: "event", Status: "active"},
					{ID: existingEntID, Kind: "entity", Status: "active"},
				}
			case *[]channel.Channel:
				*dest = []channel.Channel{{ID: chID, Status: "active"}}
			case *[]entity.Entity:
				*dest = []entity.Entity{{MemoryID: existingEntID, NodeType: "entity"}}
			}
		}); err != nil {
			t.Fatal(err)
		}

		var createTables []string
		var writtenLinks []link.Link
		if err := db.Callback().Create().After("gorm:create").Register("test:record_creates", func(db *gorm.DB) {
			if db.Statement.ConnPool != tx {
				t.Fatal("事务内写入必须复用同一事务")
			}
			createTables = append(createTables, db.Statement.Table)
			if db.Statement.Table == "link" {
				if batch, ok := db.Statement.Dest.(*[]link.Link); ok {
					writtenLinks = append(writtenLinks, (*batch)...)
				}
			}
		}); err != nil {
			t.Fatal(err)
		}

		body := fmt.Sprintf(`{
			"channel_id":"%s",
			"source_ref":"conv-42",
			"events":[{"ref":"e1","content":"部署失败","importance":0.8,"source_trust":0.9,"source":"task"}],
			"rules":[{"ref":"r1","content":"先备份","importance":0.8,"source_trust":1,"source":"user"}],
			"entities":[
				{"ref":"ent1","node_type":"entity","entity_type":"service","name":"db","tier":"long","importance":0.6,"source_trust":1,"source":"user"},
				{"ref":"attr1","node_type":"attribute","attr_key":"owner","attr_value":"ops","tier":"mid","importance":0.6,"source_trust":1,"source":"user"}
			],
			"links":[
				{"from":{"ref":"r1"},"to":{"ref":"e1"},"category":"related","description":"依据","source":"user"},
				{"from":{"memory_id":"%s"},"to":{"ref":"attr1"},"category":"attribute","description":"属性","source":"user"},
				{"from":{"ref":"e1"},"to":{"memory_id":"%s"},"category":"related","description":"历史","source":"user"}
			]
		}`, chID, existingEntID, existingEvtID)
		req, err := dto.DecodeRecordCreateRequest(strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		res, err := svc.CreateRecords(context.Background(), *req)
		if err != nil {
			t.Fatalf("CreateRecords failed: %+v", err)
		}
		if len(res.Events) != 1 || len(res.Rules) != 1 || len(res.Entities) != 2 || len(res.Links) != 3 || len(res.Memberships) != 4 {
			t.Fatalf("response counts = %+v", res)
		}
		if len(queryTables) != 3 || queryTables[0] != "memory" || queryTables[1] != "channel" || queryTables[2] != "entity" {
			t.Fatalf("query order = %v", queryTables)
		}
		if tx.begins != 1 || tx.commits != 1 || tx.rollbacks != 0 {
			t.Fatalf("tx = %+v", tx)
		}
		if len(writtenLinks) != 7 {
			t.Fatalf("written links = %d, want 7 (3 explicit + 4 memberships)", len(writtenLinks))
		}
		for _, ml := range writtenLinks[3:] {
			if ml.Category != "membership" || ml.Source != "harness" || ml.ToKind != "channel" || ml.ToRef != chID || ml.SourceRef == nil || *ml.SourceRef != "conv-42" {
				t.Fatalf("membership link = %+v", ml)
			}
		}
	})

	t.Run("pure links mode without new memories", func(t *testing.T) {
		db, tx := createTestDB(t)
		svc := newRecordTestService(db)
		if err := db.Callback().Query().After("gorm:query").Register("test:pure_links_q", func(db *gorm.DB) {
			switch dest := db.Statement.Dest.(type) {
			case *[]memory.Memory:
				*dest = []memory.Memory{{ID: existingEvtID, Kind: "event", Status: "active"}, {ID: existingEntID, Kind: "entity", Status: "active"}}
			case *[]channel.Channel:
				*dest = []channel.Channel{{ID: chID, Status: "active"}}
			}
		}); err != nil {
			t.Fatal(err)
		}
		var createTables []string
		if err := db.Callback().Create().After("gorm:create").Register("test:pure_links_c", func(db *gorm.DB) {
			createTables = append(createTables, db.Statement.Table)
		}); err != nil {
			t.Fatal(err)
		}
		req := dto.RecordCreateRequest{
			ChannelID: chID.String(),
			SourceRef: "conv-43",
			Links:     json.RawMessage(fmt.Sprintf(`[{"from":{"memory_id":"%s"},"to":{"memory_id":"%s"},"category":"related","description":"d","source":"s"}]`, existingEvtID, existingEntID)),
		}
		res, err := svc.CreateRecords(context.Background(), req)
		if err != nil {
			t.Fatalf("pure links failed: %+v", err)
		}
		if res.Events == nil || res.Rules == nil || res.Entities == nil || res.Memberships == nil || len(res.Memberships) != 0 || len(res.Links) != 1 {
			t.Fatalf("pure links response = %+v", res)
		}
		if len(createTables) != 1 || createTables[0] != "link" || tx.commits != 1 {
			t.Fatalf("createTables = %v, tx = %+v", createTables, tx)
		}
	})
}

func TestRecordCreateServiceChunked200EndpointsAnd200Links(t *testing.T) {
	chID := uuid.MustParse("019b6fc0-0000-7000-8000-000000000001")
	db, tx := createTestDB(t)
	svc := newRecordTestService(db)

	allMem := make([]memory.Memory, 200)
	var linksJSON []string
	for i := 0; i < 100; i++ {
		idA := uuid.MustParse(fmt.Sprintf("019b6fc0-0000-7000-8000-%012d", i+1))
		idB := uuid.MustParse(fmt.Sprintf("019b6fc0-0000-7000-8000-%012d", i+101))
		allMem[2*i] = memory.Memory{ID: idA, Kind: "event", Status: "active"}
		allMem[2*i+1] = memory.Memory{ID: idB, Kind: "event", Status: "active"}
		linksJSON = append(linksJSON, fmt.Sprintf(`{"from":{"memory_id":"%s"},"to":{"memory_id":"%s"},"category":"related","description":"d","source":"s"}`, idA, idB))
	}
	var eventsJSON []string
	for i := 0; i < 100; i++ {
		eventsJSON = append(eventsJSON, fmt.Sprintf(`{"ref":"e%d","content":"c%d","importance":0.6,"source_trust":1,"source":"s"}`, i, i))
	}

	memQueryBatches := 0
	if err := db.Callback().Query().After("gorm:query").Register("test:chunk_q", func(db *gorm.DB) {
		if tx.commits > 0 {
			return
		}
		switch dest := db.Statement.Dest.(type) {
		case *[]memory.Memory:
			memQueryBatches++
			if memQueryBatches == 1 {
				*dest = allMem[:100]
			} else {
				*dest = allMem[100:]
			}
		case *[]channel.Channel:
			*dest = []channel.Channel{{ID: chID, Status: "active"}}
		}
	}); err != nil {
		t.Fatal(err)
	}

	linkBatchSizes := []int{}
	if err := db.Callback().Create().After("gorm:create").Register("test:chunk_c", func(db *gorm.DB) {
		if db.Statement.Table == "link" {
			if batch, ok := db.Statement.Dest.(*[]link.Link); ok {
				linkBatchSizes = append(linkBatchSizes, len(*batch))
			}
		}
	}); err != nil {
		t.Fatal(err)
	}

	req := dto.RecordCreateRequest{
		ChannelID: chID.String(),
		SourceRef: "conv-200",
		Events:    json.RawMessage("[" + strings.Join(eventsJSON, ",") + "]"),
		Links:     json.RawMessage("[" + strings.Join(linksJSON, ",") + "]"),
	}
	res, err := svc.CreateRecords(context.Background(), req)
	if err != nil {
		t.Fatalf("200 endpoints + 200 links failed: %+v", err)
	}
	if memQueryBatches != 2 || len(res.Events) != 100 || len(res.Links) != 100 || len(res.Memberships) != 100 || tx.commits != 1 {
		t.Fatalf("memBatches=%d, res=(%d,%d,%d), tx=%+v", memQueryBatches, len(res.Events), len(res.Links), len(res.Memberships), tx)
	}
	totalWritten := 0
	for _, sz := range linkBatchSizes {
		if sz > 100 {
			t.Fatalf("link batch size %d exceeded 100", sz)
		}
		totalWritten += sz
	}
	if totalWritten != 200 {
		t.Fatalf("total link writes = %d, want 200", totalWritten)
	}
}

func TestRecordCreateServiceEndpointAndAttributeErrors(t *testing.T) {
	chID := uuid.MustParse("019b6fc0-0000-7000-8000-000000000001")
	memA := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	memB := uuid.MustParse("019b6fc0-0000-7000-8000-000000000012")

	t.Run("unavailable db", func(t *testing.T) {
		svc := newRecordTestService(nil)
		_, err := svc.CreateRecords(context.Background(), dto.RecordCreateRequest{})
		code, _, _, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
		if code != apperr.CodeServiceUnavailable {
			t.Fatalf("code = %d, want 900002", code)
		}
	})

	t.Run("missing channel returns 100004", func(t *testing.T) {
		db, tx := createTestDB(t)
		svc := newRecordTestService(db)
		req := dto.RecordCreateRequest{
			ChannelID: chID.String(),
			SourceRef: "c",
			Events:    json.RawMessage(`[{"ref":"e1","content":"x","importance":0.6,"source_trust":1,"source":"s"}]`),
		}
		_, err := svc.CreateRecords(context.Background(), req)
		code, _, details, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
		failure := details.(*dto.CreateError)
		if code != apperr.CodeResourceNotFound || failure.Outcome != "not_applied" || tx.rollbacks != 1 || failure.Issues[0].Path != "channel_id" {
			t.Fatalf("code=%d, details=%+v, tx=%+v", code, failure, tx)
		}
	})

	t.Run("missing memory returns 200001", func(t *testing.T) {
		db, tx := createTestDB(t)
		svc := newRecordTestService(db)
		_ = db.Callback().Query().After("gorm:query").Register("test:missing_mem", func(db *gorm.DB) {
			if dest, ok := db.Statement.Dest.(*[]channel.Channel); ok {
				*dest = []channel.Channel{{ID: chID, Status: "active"}}
			}
		})
		req := dto.RecordCreateRequest{
			ChannelID: chID.String(),
			SourceRef: "c",
			Links:     json.RawMessage(fmt.Sprintf(`[{"from":{"memory_id":"%s"},"to":{"memory_id":"%s"},"category":"related","description":"d","source":"s"}]`, memA, memB)),
		}
		_, err := svc.CreateRecords(context.Background(), req)
		code, _, details, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
		failure := details.(*dto.CreateError)
		if code != apperr.CodeMemoryNotFound || failure.Outcome != "not_applied" || len(failure.Issues) != 2 || tx.rollbacks != 1 {
			t.Fatalf("code=%d, details=%+v, tx=%+v", code, failure, tx)
		}
	})

	t.Run("existing attribute endpoint wrong kind or node_type returns 100001", func(t *testing.T) {
		db, tx := createTestDB(t)
		svc := newRecordTestService(db)
		_ = db.Callback().Query().After("gorm:query").Register("test:bad_attr", func(db *gorm.DB) {
			switch dest := db.Statement.Dest.(type) {
			case *[]memory.Memory:
				*dest = []memory.Memory{
					{ID: memA, Kind: "event", Status: "active"},
					{ID: memB, Kind: "entity", Status: "active"},
				}
			case *[]channel.Channel:
				*dest = []channel.Channel{{ID: chID, Status: "active"}}
			case *[]entity.Entity:
				*dest = []entity.Entity{{MemoryID: memB, NodeType: "entity"}}
			}
		})
		req := dto.RecordCreateRequest{
			ChannelID: chID.String(),
			SourceRef: "c",
			Links:     json.RawMessage(fmt.Sprintf(`[{"from":{"memory_id":"%s"},"to":{"memory_id":"%s"},"category":"attribute","description":"d","source":"s"}]`, memA, memB)),
		}
		_, err := svc.CreateRecords(context.Background(), req)
		code, _, details, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
		failure := details.(*dto.CreateError)
		if code != apperr.CodeInvalidArgument || len(failure.Issues) != 2 || failure.Issues[0].Path != "links[0].from" || failure.Issues[1].Path != "links[0].to" || tx.rollbacks != 1 {
			t.Fatalf("code=%d, details=%+v, tx=%+v", code, failure, tx)
		}
	})

	t.Run("active duplicate link in db returns 100005", func(t *testing.T) {
		db, tx := createTestDB(t)
		svc := newRecordTestService(db)
		_ = db.Callback().Query().After("gorm:query").Register("test:dup_db", func(db *gorm.DB) {
			switch dest := db.Statement.Dest.(type) {
			case *[]memory.Memory:
				*dest = []memory.Memory{{ID: memA, Kind: "event", Status: "active"}, {ID: memB, Kind: "event", Status: "active"}}
			case *[]channel.Channel:
				*dest = []channel.Channel{{ID: chID, Status: "active"}}
			case *[]link.Link:
				*dest = []link.Link{{FromKind: "memory", FromRef: memA, ToKind: "memory", ToRef: memB, Category: "related", Status: "active"}}
			}
		})
		req := dto.RecordCreateRequest{
			ChannelID: chID.String(),
			SourceRef: "c",
			Links:     json.RawMessage(fmt.Sprintf(`[{"from":{"memory_id":"%s"},"to":{"memory_id":"%s"},"category":"related","description":"d","source":"s"}]`, memA, memB)),
		}
		_, err := svc.CreateRecords(context.Background(), req)
		code, _, details, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
		failure := details.(*dto.CreateError)
		if code != apperr.CodeResourceConflict || failure.Issues[0].Path != "links[0]" || tx.rollbacks != 1 {
			t.Fatalf("code=%d, details=%+v, tx=%+v", code, failure, tx)
		}
	})

	t.Run("commit unknown returns IDs", func(t *testing.T) {
		db, tx := createTestDB(t)
		tx.commitError = errors.New("connection lost")
		svc := newRecordTestService(db)
		_ = db.Callback().Query().After("gorm:query").Register("test:commit_unknown", func(db *gorm.DB) {
			if dest, ok := db.Statement.Dest.(*[]channel.Channel); ok {
				*dest = []channel.Channel{{ID: chID, Status: "active"}}
			}
		})
		req := dto.RecordCreateRequest{
			ChannelID: chID.String(),
			SourceRef: "c",
			Events:    json.RawMessage(`[{"ref":"e1","content":"x","importance":0.6,"source_trust":1,"source":"s"}]`),
		}
		_, err := svc.CreateRecords(context.Background(), req)
		code, _, details, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
		failure := details.(*dto.CreateError)
		if code != apperr.CodeDatabaseError || failure.Stage != "commit" || failure.Outcome != "unknown" || len(failure.IDs) != 2 {
			t.Fatalf("code=%d, details=%+v", code, failure)
		}
	})

	t.Run("rollback failure upgrades to unknown with IDs", func(t *testing.T) {
		rawDB, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=unused"), &gorm.Config{
			DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		rbTx := &failingRollbackTx{ConnPool: rawDB.Statement.ConnPool, rollbackErr: errors.New("rb lost")}
		rawDB.Statement.ConnPool = &failingRollbackPool{ConnPool: rawDB.Statement.ConnPool, tx: rbTx}
		svc := newRecordTestService(rawDB)
		_ = rawDB.Callback().Query().After("gorm:query").Register("test:rb_q", func(db *gorm.DB) {
			if dest, ok := db.Statement.Dest.(*[]channel.Channel); ok {
				*dest = []channel.Channel{{ID: chID, Status: "active"}}
			}
		})
		_ = rawDB.Callback().Create().After("gorm:create").Register("test:rb_c", func(db *gorm.DB) {
			if db.Statement.Table == "event" {
				db.AddError(errors.New("write event boom"))
			}
		})
		req := dto.RecordCreateRequest{
			ChannelID: chID.String(),
			SourceRef: "c",
			Events:    json.RawMessage(`[{"ref":"e1","content":"x","importance":0.6,"source_trust":1,"source":"s"}]`),
		}
		_, err = svc.CreateRecords(context.Background(), req)
		var failure *dto.CreateError
		if !errors.As(err, &failure) || failure.Outcome != "unknown" || len(failure.IDs) != 1 {
			t.Fatalf("failure = %+v, err = %v", failure, err)
		}
	})
}

type failingRollbackPool struct {
	gorm.ConnPool
	tx *failingRollbackTx
}

func (p *failingRollbackPool) BeginTx(context.Context, *sql.TxOptions) (gorm.ConnPool, error) {
	return p.tx, nil
}

type failingRollbackTx struct {
	gorm.ConnPool
	rollbackErr error
}

func (tx *failingRollbackTx) Commit() error   { return nil }
func (tx *failingRollbackTx) Rollback() error { return tx.rollbackErr }
