package rule

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestRuleServiceCondition(t *testing.T) {
	id := uuid.MustParse("0194abcd-0000-7000-8000-000000000001")
	blank := " \t\n"
	item := Rule{MemoryID: id, Content: "先给结论", Condition: &blank}
	if err := normalizeModel(&item); err != nil || item.Condition != nil {
		t.Fatal("空白条件必须规范为 SQL NULL")
	}
	fields, err := normalizeFields(map[string]any{"condition": blank})
	if err != nil || fields["condition"] != nil {
		t.Fatal("更新空白条件必须写 NULL")
	}
	if _, err := normalizeFields(map[string]any{"content": nil}); !errors.Is(err, gorm.ErrInvalidData) {
		t.Fatal("正文不允许 null")
	}
	repo := NewRuleRepository(nil)
	tx, err := gorm.Open(postgres.New(postgres.Config{DSN: "host=127.0.0.1 user=unused dbname=unused sslmode=disable"}), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := NewRuleService(repo).Create(context.Background(), tx, &item); err != nil {
		t.Fatalf("显式 tx 应覆盖 nil db: %v", err)
	}
}
