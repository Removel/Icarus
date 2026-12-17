package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/rule"
	"gorm.io/gorm"
)

func ruleTestRequest() dto.RuleCreateRequest {
	importance, trust := float32(0), float32(1)
	condition := "  "
	return dto.RuleCreateRequest{Content: "先给结论", Condition: &condition, Importance: &importance, SourceTrust: &trust, Source: "conversation", DecayDays: json.RawMessage("null")}
}

func TestRuleCreateServiceWrites(t *testing.T) {
	for _, batch := range []bool{false, true} {
		db, tx := createTestDB(t)
		svc := NewRuleCreateService(db, memory.NewMemoryService(memory.NewMemoryRepository(nil)), rule.NewRuleService(rule.NewRuleRepository(nil)), new(testGraphWriter), 5000000000, testEmbedder{})
		writes := 0
		if err := db.Callback().Create().After("gorm:create").Register("test:rule_tx", func(db *gorm.DB) {
			if db.Statement.ConnPool != tx {
				t.Fatal("主副表必须使用同一事务")
			}
			writes++
		}); err != nil {
			t.Fatal(err)
		}
		var results []dto.RuleCreateResponse
		if batch {
			var err error
			results, err = svc.CreateRuleBatch(context.Background(), []dto.RuleCreateRequest{ruleTestRequest(), ruleTestRequest()})
			if err != nil {
				t.Fatal(err)
			}
		} else {
			result, err := svc.CreateRule(context.Background(), ruleTestRequest())
			if err != nil {
				t.Fatal(err)
			}
			results = []dto.RuleCreateResponse{*result}
		}
		for _, result := range results {
			if result.Memory.ID.Version() != 7 || result.Rule.MemoryID != result.Memory.ID || result.Memory.Kind != "rule" || result.Memory.Tier != "long" || result.Rule.Condition != nil {
				t.Fatalf("规则身份、长期策略或条件规范化错误: %+v", result)
			}
		}
		if writes != 2*len(results) || tx.begins != 1 || tx.commits != 1 || tx.rollbacks != 0 {
			t.Fatalf("事务生命周期不正确: writes=%d, tx=%+v", writes, tx)
		}
	}
}

func TestRuleCreateServiceFailure(t *testing.T) {
	db, tx := createTestDB(t)
	svc := NewRuleCreateService(db, memory.NewMemoryService(memory.NewMemoryRepository(nil)), rule.NewRuleService(rule.NewRuleRepository(nil)), new(testGraphWriter), 5000000000, testEmbedder{})
	bad := ruleTestRequest()
	bad.Content = " "
	if _, err := svc.CreateRuleBatch(context.Background(), []dto.RuleCreateRequest{ruleTestRequest(), bad}); err == nil || tx.begins != 0 {
		t.Fatalf("预检查失败不能写入: %v", err)
	}
	storageError := errors.New("private database details")
	rules := 0
	if err := db.Callback().Create().Before("gorm:create").Register("test:rule_failure", func(db *gorm.DB) {
		if db.Statement.Table == "rule" {
			rules++
			if rules == 2 {
				db.AddError(storageError)
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	results, err := svc.CreateRuleBatch(context.Background(), []dto.RuleCreateRequest{ruleTestRequest(), ruleTestRequest()})
	var failure *dto.CreateError
	if results != nil || !errors.Is(err, storageError) || !errors.As(err, &failure) || failure.Stage != "write_rule" || failure.Outcome != "rolled_back" || failure.Issues[0].ObjectType != "rule" || failure.Issues[0].Index == nil || *failure.Issues[0].Index != 1 || tx.rollbacks != 1 || tx.commits != 0 {
		t.Fatalf("必须定位并回滚第二条规则失败: result=%v, error=%#v, tx=%+v", results, err, tx)
	}
}
