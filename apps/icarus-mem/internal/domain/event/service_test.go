package event

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestEventServiceTimeRange(t *testing.T) {
	for _, value := range []string{`["2026-01-01 00:00:00+00","2026-01-02 00:00:00+00")`, `["2026-01-01T00:00:00Z","2026-01-02T00:00:00Z")`, `(,"2026-01-02 00:00:00+00"]`, `(,)`} {
		if err := ValidateTimeRange(&value); err != nil {
			t.Fatalf("合法范围 %s: %v", value, err)
		}
	}
	for _, value := range []string{"empty", "invalid", `["2026-01-02 00:00:00+00","2026-01-01 00:00:00+00")`} {
		if !errors.Is(ValidateTimeRange(&value), gorm.ErrInvalidData) {
			t.Fatalf("应拒绝范围 %s", value)
		}
	}
	if _, err := normalizeFields(map[string]any{"content": nil}); !errors.Is(err, gorm.ErrInvalidData) {
		t.Fatal("正文不允许 null")
	}
	id := uuid.MustParse("0194abcd-0000-7000-8000-000000000001")
	repo := NewEventRepository(nil)
	tx, err := gorm.Open(postgres.New(postgres.Config{DSN: "host=127.0.0.1 user=unused dbname=unused sslmode=disable"}), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := NewEventService(repo).Create(context.Background(), tx, &Event{MemoryID: id, Content: "事件"}); err != nil {
		t.Fatalf("显式 tx 应覆盖 nil db: %v", err)
	}
}
