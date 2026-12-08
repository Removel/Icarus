package handler

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
)

func TestLinkDeleteHandler(t *testing.T) {
	id := uuid.MustParse("019b6fc0-0000-7000-8000-000000000041")
	db := newHandlerTestDB(t)
	missingMode := false
	_ = db.Callback().Query().After("gorm:query").Register("test:lhq", func(d *gorm.DB) {
		if _, inTx := d.Statement.ConnPool.(*handlerTestTx); !inTx {
			return
		}
		if missingMode {
			return
		}
		if dest, ok := d.Statement.Dest.(*[]link.Link); ok {
			*dest = []link.Link{{ID: id, Status: "active"}}
		}
	})
	_ = db.Callback().Update().After("gorm:update").Register("test:lhu", func(d *gorm.DB) { d.RowsAffected = 1 })
	_ = db.Callback().Delete().After("gorm:delete").Register("test:lhd", func(d *gorm.DB) { d.RowsAffected = 1 })

	router := newHandlerTestRouter(t, db, nil)
	batchBody := `{"ids":["` + id.String() + `"]}`

	for _, tc := range []struct {
		path, body string
	}{
		{"/api/app/links/" + id.String(), ""},
		{"/api/app/links/batch", batchBody},
		{"/api/app/links/" + id.String() + "/hard", ""},
		{"/api/app/links/batch/hard", batchBody},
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

	wMissing := httptest.NewRecorder()
	router.ServeHTTP(wMissing, httptest.NewRequest("DELETE", "/api/app/links/batch", strings.NewReader(`{}`)))
	var missingBody struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(wMissing.Body.Bytes(), &missingBody); err != nil || wMissing.Code != 200 || missingBody.Code != 100002 {
		t.Fatalf("缺少 ids 期望 100002, got HTTP %d %s", wMissing.Code, wMissing.Body)
	}

	missingMode = true
	wMiss := httptest.NewRecorder()
	router.ServeHTTP(wMiss, httptest.NewRequest("DELETE", "/api/app/links/"+id.String(), nil))
	var missResp struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(wMiss.Body.Bytes(), &missResp); err != nil || wMiss.Code != 200 || missResp.Code != 100004 {
		t.Fatalf("缺失 link 期望 100004, got HTTP %d %s", wMiss.Code, wMiss.Body)
	}
}
