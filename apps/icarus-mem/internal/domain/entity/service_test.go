package entity

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestEntityServiceValidation(t *testing.T) {
	id := uuid.MustParse("0194abcd-0000-7000-8000-000000000001")
	key := "偏好"
	item := Entity{MemoryID: id, NodeType: "attribute", AttrKey: &key}
	for _, raw := range []string{"null", "0", "false", `""`, "[]", "{}"} {
		item.AttrValue = datatypes.JSON(raw)
		if err := validateModel(&item); err != nil {
			t.Fatalf("合法属性 %s: %v", raw, err)
		}
	}
	item.AttrValue = nil
	if !errors.Is(validateModel(&item), gorm.ErrInvalidData) {
		t.Fatal("属性不能使用 SQL NULL")
	}
	if _, err := normalizeFields(map[string]any{"memory_id": id}); !errors.Is(err, gorm.ErrInvalidData) {
		t.Fatal("必须拒绝主键更新")
	}
	repo := NewEntityRepository(nil)
	// 关闭 ping 与默认事务，DryRun 只生成 SQL，不发出数据库请求。
	tx, err := gorm.Open(postgres.New(postgres.Config{DSN: "host=127.0.0.1 user=unused dbname=unused sslmode=disable"}), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	item.AttrValue = datatypes.JSON("false")
	if err := NewEntityService(repo).Create(context.Background(), tx, &item); err != nil {
		t.Fatalf("显式 tx 应覆盖 nil db: %v", err)
	}
}
