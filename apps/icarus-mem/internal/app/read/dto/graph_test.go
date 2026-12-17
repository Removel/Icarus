package dto

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
)

func TestEvolutionAndLinkSearchDTO(t *testing.T) {
	id1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")

	ev, err := DecodeEvolutionSearchRequest(strings.NewReader(`{"memory_id":"` + id1.String() + `"}`))
	if err != nil || ev.Direction != "both" || ev.MaxDepth != 5 || ev.IncludeArchived {
		t.Fatalf("Evolution 默认值异常: ev=%+v err=%v", ev, err)
	}
	if _, err := DecodeEvolutionSearchRequest(strings.NewReader(`{"memory_id":"` + id1.String() + `","max_depth":11}`)); err == nil {
		t.Fatal("max_depth>10 必须报错")
	}

	ls, err := DecodeLinkSearchRequest(strings.NewReader(`{"anchor_id":"` + id1.String() + `"}`))
	if err != nil || ls.AnchorKind != "memory" || ls.Direction != "both" || ls.Depth != 1 || ls.Limit != 50 {
		t.Fatalf("LinkSearch 默认值异常: ls=%+v err=%v", ls, err)
	}
	_, err = DecodeLinkSearchRequest(strings.NewReader(`{"anchor_id":"` + id1.String() + `","categories":["related","related"]}`))
	code, _, _, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
	if code != apperr.CodeInvalidArgument {
		t.Fatalf("重复 category 期望 100001, got %d", code)
	}
}
