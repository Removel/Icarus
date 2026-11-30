package entity

import (
	"context"
	"errors"
	"testing"

	"gorm.io/gorm"
)

func TestEntityRepositoryBatchGuards(t *testing.T) {
	repo := NewEntityRepository(nil)
	if rows, err := repo.GetBatch(context.Background(), nil, nil); err != nil || rows == nil || len(rows) != 0 {
		t.Fatal("空批量查询必须返回空数组")
	}
	if !errors.Is(repo.DeleteBatch(context.Background(), nil, nil), gorm.ErrEmptySlice) {
		t.Fatal("必须拒绝空批量删除")
	}
}
