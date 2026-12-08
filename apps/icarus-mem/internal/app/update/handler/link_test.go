package handler

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

func TestLinkUpdateHandler(t *testing.T) {
	id := uuid.MustParse("019b6fc0-0000-7000-8000-000000000041")
	m1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	c1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000031")

	db := newHandlerTestDB(t)
	_ = db.Callback().Query().After("gorm:query").Register("test:lhuq", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			*dest = []memory.Memory{{ID: m1, Kind: "event", Status: "active"}}
		case *[]channel.Channel:
			*dest = []channel.Channel{{ID: c1, Status: "active"}}
		case *[]link.Link:
			if strings.Contains(d.Statement.SQL.String(), "id IN") {
				*dest = []link.Link{{ID: id, FromKind: "memory", FromRef: m1, ToKind: "channel", ToRef: c1, Category: "membership", Status: "archived"}}
			}
		}
	})
	_ = db.Callback().Update().After("gorm:update").Register("test:lhuu", func(d *gorm.DB) { d.RowsAffected = 1 })

	router := newHandlerTestRouter(t, db, nil)
	for _, tc := range []struct{ path, body string }{
		{"/api/app/links/" + id.String(), `{"status":"active"}`},
		{"/api/app/links/batch", `{"items":[{"id":"` + id.String() + `","description":"说明"}]}`},
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("PATCH", tc.path, strings.NewReader(tc.body)))
		var resp struct{ Code int }
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || w.Code != 200 || resp.Code != 0 {
			t.Fatalf("PATCH %s 失败: HTTP %d %s, err=%v", tc.path, w.Code, w.Body, err)
		}
	}

	wBad := httptest.NewRecorder()
	router.ServeHTTP(wBad, httptest.NewRequest("PATCH", "/api/app/links/"+id.String(), strings.NewReader(`{"category":"related"}`)))
	var resBad struct{ Code int }
	if _ = json.Unmarshal(wBad.Body.Bytes(), &resBad); resBad.Code != 100003 {
		t.Fatalf("禁止修改 category 期望 100003, got %s", wBad.Body)
	}
}
