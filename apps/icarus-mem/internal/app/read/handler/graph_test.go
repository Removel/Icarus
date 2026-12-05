package handler

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

func TestGraphReadHandlersEvolutionAndLinks(t *testing.T) {
	m1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	db := newReadHandlerTestDB(t)
	_ = db.Callback().Query().After("gorm:query").Register("test:ghq", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			*dest = []memory.Memory{{ID: m1, Kind: "event", Status: "active"}}
		case *[]event.Event:
			*dest = []event.Event{{MemoryID: m1, Content: "事件"}}
		}
	})

	router := newReadHandlerTestRouter(t, db, nil)

	wEv := httptest.NewRecorder()
	router.ServeHTTP(wEv, httptest.NewRequest("POST", "/api/app/memories/search/evolution", strings.NewReader(`{"memory_id":"`+m1.String()+`"}`)))
	var resEv struct {
		Code int `json:"code"`
		Data struct {
			Nodes []any `json:"nodes"`
		} `json:"data"`
	}
	if err := json.Unmarshal(wEv.Body.Bytes(), &resEv); err != nil || wEv.Code != 200 || resEv.Code != 0 || len(resEv.Data.Nodes) != 1 {
		t.Fatalf("evolution search 失败: HTTP %d %s, err=%v", wEv.Code, wEv.Body, err)
	}

	wLn := httptest.NewRecorder()
	router.ServeHTTP(wLn, httptest.NewRequest("POST", "/api/app/memories/search/links", strings.NewReader(`{"anchor_id":"`+m1.String()+`"}`)))
	var resLn struct {
		Code int `json:"code"`
		Data struct {
			Neighbors []any `json:"neighbors"`
		} `json:"data"`
	}
	if err := json.Unmarshal(wLn.Body.Bytes(), &resLn); err != nil || wLn.Code != 200 || resLn.Code != 0 || resLn.Data.Neighbors == nil {
		t.Fatalf("link search 失败: HTTP %d %s, err=%v", wLn.Code, wLn.Body, err)
	}
}
