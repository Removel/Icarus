package utils

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

func TestWriteCreateWithoutDatabase(t *testing.T) {
	called := false
	err := WriteCreate(context.Background(), nil, nil, "entity", []memory.Memory{{}}, false, func(*gorm.DB, int, uuid.UUID) error {
		called = true
		return nil
	})
	var failure *dto.CreateError
	if called || !errors.Is(err, gorm.ErrInvalidDB) || !errors.As(err, &failure) || failure.Stage != "begin" || failure.Outcome != "not_applied" || len(failure.Issues) != 1 || failure.Issues[0].ObjectType != "entity" {
		t.Fatalf("缺少数据库时应在副表回调之前返回未写入错误: called=%v, error=%#v", called, err)
	}
}
