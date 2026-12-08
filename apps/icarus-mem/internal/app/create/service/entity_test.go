package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/entity"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"gorm.io/gorm"
)

func entityTestRequest(attribute bool) dto.EntityCreateRequest {
	importance, trust := float32(0), float32(1)
	request := dto.EntityCreateRequest{NodeType: "entity", Tier: "long", Importance: &importance, SourceTrust: &trust, Source: "conversation", DecayDays: json.RawMessage("null")}
	if attribute {
		key := "偏好"
		request.NodeType, request.AttrKey, request.AttrValue = "attribute", &key, json.RawMessage("false")
	} else {
		kind, name := "person", "张三"
		request.EntityType, request.Name = &kind, &name
	}
	return request
}

func TestEntityCreateServiceWrites(t *testing.T) {
	for _, batch := range []bool{false, true} {
		db, tx := createTestDB(t)
		svc := NewEntityCreateService(db, memory.NewMemoryService(memory.NewMemoryRepository(nil)), entity.NewEntityService(entity.NewEntityRepository(nil)), new(testGraphWriter), 5000000000, testEmbedder{})
		writes := 0
		if err := db.Callback().Create().After("gorm:create").Register("test:entity_tx", func(db *gorm.DB) {
			if db.Statement.ConnPool != tx {
				t.Fatal("主副表必须使用同一事务")
			}
			writes++
		}); err != nil {
			t.Fatal(err)
		}
		var results []dto.EntityCreateResponse
		if batch {
			var err error
			results, err = svc.CreateEntityBatch(context.Background(), []dto.EntityCreateRequest{entityTestRequest(false), entityTestRequest(true)})
			if err != nil {
				t.Fatal(err)
			}
		} else {
			result, err := svc.CreateEntity(context.Background(), entityTestRequest(false))
			if err != nil {
				t.Fatal(err)
			}
			results = []dto.EntityCreateResponse{*result}
		}
		for _, result := range results {
			if result.Memory.ID.Version() != 7 || result.Entity.MemoryID != result.Memory.ID || result.Memory.Kind != "entity" || result.Memory.Status != "active" {
				t.Fatalf("身份或类别错误: %+v", result)
			}
		}
		if batch && (results[0].Entity.NodeType != "entity" || results[1].Entity.NodeType != "attribute" || string(results[1].Entity.AttrValue) != "false" || results[0].Memory.ID == results[1].Memory.ID) {
			t.Fatalf("批次应保留实体与属性的区别以及独立身份: %+v", results)
		}
		if writes != 2*len(results) || tx.begins != 1 || tx.commits != 1 || tx.rollbacks != 0 {
			t.Fatalf("事务生命周期不正确: writes=%d, tx=%+v", writes, tx)
		}
	}
}

func TestEntityCreateServiceFailure(t *testing.T) {
	db, tx := createTestDB(t)
	svc := NewEntityCreateService(db, memory.NewMemoryService(memory.NewMemoryRepository(nil)), entity.NewEntityService(entity.NewEntityRepository(nil)), new(testGraphWriter), 5000000000, testEmbedder{})
	bad := entityTestRequest(true)
	bad.AttrValue = nil
	if _, err := svc.CreateEntityBatch(context.Background(), []dto.EntityCreateRequest{entityTestRequest(false), bad}); err == nil || tx.begins != 0 {
		t.Fatalf("属性预检查失败不能写入: %v", err)
	}
	storageError := errors.New("private database details")
	entities := 0
	if err := db.Callback().Create().Before("gorm:create").Register("test:entity_failure", func(db *gorm.DB) {
		if db.Statement.Table == "entity" {
			entities++
			if entities == 2 {
				db.AddError(storageError)
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	results, err := svc.CreateEntityBatch(context.Background(), []dto.EntityCreateRequest{entityTestRequest(false), entityTestRequest(true)})
	var failure *dto.CreateError
	if results != nil || !errors.Is(err, storageError) || !errors.As(err, &failure) || failure.Stage != "write_entity" || failure.Outcome != "rolled_back" || failure.Issues[0].Index == nil || *failure.Issues[0].Index != 1 || tx.rollbacks != 1 || tx.commits != 0 {
		t.Fatalf("属性写入失败必须定位并回滚整批: result=%v, error=%#v, tx=%+v", results, err, tx)
	}
}
