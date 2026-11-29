package link

import (
	"context"
	"testing"
)

func TestLinkRepositoryBatchGuards(t *testing.T) {
	if err := NewLinkRepository(nil).UpdateBatch(context.Background(), nil, nil); err == nil {
		t.Fatal("应拒绝空批量更新")
	}
}
