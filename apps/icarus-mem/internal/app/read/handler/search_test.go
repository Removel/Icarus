package handler

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

func TestSearchHandlersShallowAndUnified(t *testing.T) {
	chID := uuid.MustParse("019b6fc0-0000-7000-8000-000000000031")
	mID := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")

	db := newReadHandlerTestDB(t)
	_ = db.Callback().Query().After("gorm:query").Register("test:shq", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]channel.Channel:
			*dest = []channel.Channel{{ID: chID, Status: "active"}}
		case *[]link.Link:
			if strings.Contains(d.Statement.SQL.String(), "to_kind = $") && !strings.Contains(d.Statement.SQL.String(), "from_kind = $") {
				*dest = []link.Link{{ID: uuid.Must(uuid.NewV7()), FromKind: "memory", FromRef: mID, ToKind: "channel", ToRef: chID, Category: "membership"}}
			}
		case *[]uuid.UUID:
			*dest = []uuid.UUID{mID}
		case *[]memory.Memory:
			*dest = []memory.Memory{{ID: mID, Kind: "event", Status: "active", Tier: "long", Importance: 0.8, SourceTrust: 1}}
		case *[]event.Event:
			*dest = []event.Event{{MemoryID: mID, Content: "部署文档"}}
		}
	})

	router := newReadHandlerTestRouter(t, db, nil)

	wShallow := httptest.NewRecorder()
	router.ServeHTTP(wShallow, httptest.NewRequest("POST", "/api/app/memories/recall/shallow", strings.NewReader(`{"channel_id":"`+chID.String()+`","mode":"bootstrap"}`)))
	var resShallow struct {
		Code int `json:"code"`
		Data struct {
			Items []any `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(wShallow.Body.Bytes(), &resShallow); err != nil || wShallow.Code != 200 || resShallow.Code != 0 || len(resShallow.Data.Items) != 1 {
		t.Fatalf("shallow recall 失败: HTTP %d %s, err=%v", wShallow.Code, wShallow.Body, err)
	}

	wSearch := httptest.NewRecorder()
	router.ServeHTTP(wSearch, httptest.NewRequest("POST", "/api/app/memories/search", strings.NewReader(`{"query":"部署"}`)))
	var resSearch struct {
		Code int `json:"code"`
		Data struct {
			TotalCandidates int   `json:"total_candidates"`
			Items           []any `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(wSearch.Body.Bytes(), &resSearch); err != nil || wSearch.Code != 200 || resSearch.Code != 0 || resSearch.Data.TotalCandidates != 1 || len(resSearch.Data.Items) != 1 {
		t.Fatalf("unified search 失败: HTTP %d %s, err=%v", wSearch.Code, wSearch.Body, err)
	}
}
