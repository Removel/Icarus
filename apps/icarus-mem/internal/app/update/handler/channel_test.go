package handler

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
)

func TestChannelUpdateHandler(t *testing.T) {
	id := uuid.MustParse("019b6fc0-0000-7000-8000-000000000031")
	db := newHandlerTestDB(t)
	missing := false
	_ = db.Callback().Query().After("gorm:query").Register("test:chhq", func(d *gorm.DB) {
		if missing {
			return
		}
		if dest, ok := d.Statement.Dest.(*[]channel.Channel); ok {
			if !strings.Contains(d.Statement.SQL.String(), "name IN") {
				*dest = []channel.Channel{{ID: id, Name: "工作", Status: "deleted"}}
			}
		}
	})
	_ = db.Callback().Update().After("gorm:update").Register("test:chhu", func(d *gorm.DB) { d.RowsAffected = 1 })

	router := newHandlerTestRouter(t, db, nil)
	for _, tc := range []struct{ path, body string }{
		{"/api/app/channels/" + id.String(), `{"status":"active"}`},
		{"/api/app/channels/batch", `{"items":[{"id":"` + id.String() + `","description":"说明"}]}`},
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("PATCH", tc.path, strings.NewReader(tc.body)))
		var resp struct{ Code int }
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || w.Code != 200 || resp.Code != 0 {
			t.Fatalf("PATCH %s 失败: HTTP %d %s, err=%v", tc.path, w.Code, w.Body, err)
		}
	}

	missing = true
	wMiss := httptest.NewRecorder()
	router.ServeHTTP(wMiss, httptest.NewRequest("PATCH", "/api/app/channels/"+id.String(), strings.NewReader(`{"description":"x"}`)))
	var resMiss struct{ Code int }
	if _ = json.Unmarshal(wMiss.Body.Bytes(), &resMiss); resMiss.Code != 100004 {
		t.Fatalf("缺失 channel 期望 100004, got %s", wMiss.Body)
	}
}
