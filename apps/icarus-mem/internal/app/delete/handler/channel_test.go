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

func TestChannelDeleteHandler(t *testing.T) {
	id := uuid.MustParse("019b6fc0-0000-7000-8000-000000000031")
	db := newHandlerTestDB(t)
	missingMode := false
	_ = db.Callback().Query().After("gorm:query").Register("test:chq", func(d *gorm.DB) {
		if missingMode {
			return
		}
		if dest, ok := d.Statement.Dest.(*[]channel.Channel); ok {
			*dest = []channel.Channel{{ID: id, Status: "active"}}
		}
	})
	_ = db.Callback().Update().After("gorm:update").Register("test:chu", func(d *gorm.DB) { d.RowsAffected = 1 })
	_ = db.Callback().Delete().After("gorm:delete").Register("test:chd", func(d *gorm.DB) { d.RowsAffected = 1 })

	router := newHandlerTestRouter(t, db, nil)
	batchBody := `{"ids":["` + id.String() + `"]}`

	for _, tc := range []struct {
		path, body string
	}{
		{"/api/app/channels/" + id.String(), ""},
		{"/api/app/channels/batch", batchBody},
		{"/api/app/channels/" + id.String() + "/hard", ""},
		{"/api/app/channels/batch/hard", batchBody},
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("DELETE", tc.path, strings.NewReader(tc.body)))
		var resp struct {
			Code int `json:"code"`
			Data struct {
				DeletedIDs           []uuid.UUID `json:"deleted_ids"`
				CascadedLinkIDs      []uuid.UUID `json:"cascaded_link_ids"`
				BrokenEvolutionLinks []any       `json:"broken_evolution_links"`
			} `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || w.Code != 200 || resp.Code != 0 ||
			len(resp.Data.DeletedIDs) != 1 || resp.Data.DeletedIDs[0] != id ||
			resp.Data.CascadedLinkIDs == nil || resp.Data.BrokenEvolutionLinks == nil {
			t.Fatalf("DELETE %s 失败: HTTP %d %s, err=%v", tc.path, w.Code, w.Body, err)
		}
	}

	wBad := httptest.NewRecorder()
	router.ServeHTTP(wBad, httptest.NewRequest("DELETE", "/api/app/channels/00000000-0000-0000-0000-000000000000/hard", nil))
	var badResp struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(wBad.Body.Bytes(), &badResp); err != nil || wBad.Code != 200 || badResp.Code != 100001 {
		t.Fatalf("零值 UUID 期望 100001, got HTTP %d %s", wBad.Code, wBad.Body)
	}

	missingMode = true
	wMiss := httptest.NewRecorder()
	router.ServeHTTP(wMiss, httptest.NewRequest("DELETE", "/api/app/channels/"+id.String(), nil))
	var missResp struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(wMiss.Body.Bytes(), &missResp); err != nil || wMiss.Code != 200 || missResp.Code != 100004 {
		t.Fatalf("缺失 channel 期望 100004, got HTTP %d %s", wMiss.Code, wMiss.Body)
	}
}
