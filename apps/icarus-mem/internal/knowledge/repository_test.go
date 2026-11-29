package knowledge

import (
	"context"
	"testing"
)

func TestKnowledgeRepositoryBatchGuards(t *testing.T) {
	items, err := NewKnowledgeRepository(nil).GetBatch(context.Background(), nil, nil)
	if err != nil || items == nil || len(items) != 0 {
		t.Fatalf("空 ID 应得到空数组: %v", err)
	}
	if err := NewKnowledgeRepository(nil).DeleteBatch(context.Background(), nil, nil); err == nil {
		t.Fatal("应拒绝空批量删除")
	}
}
