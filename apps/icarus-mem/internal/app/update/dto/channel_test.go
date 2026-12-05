package dto

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
)

func TestChannelUpdateDecode(t *testing.T) {
	id1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000031")

	plan, err := DecodeChannelUpdate(id1, strings.NewReader(`{"name":" 新主题 ","status":"active"}`))
	if err != nil || plan.Fields["name"] != "新主题" || plan.Fields["status"] != "active" {
		t.Fatalf("合法 channel 更新失败: plan=%+v err=%v", plan, err)
	}

	for _, body := range []string{`{"status":"deleted"}`, `{"name":"  "}`, `{"description":""}`} {
		_, err := DecodeChannelUpdate(id1, strings.NewReader(body))
		code, _, _, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
		if code != apperr.CodeInvalidArgument {
			t.Fatalf("%s 期望 100001, got %d (%v)", body, code, err)
		}
	}
}
