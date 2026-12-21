package handler

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/entity"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/rule"
)

func TestMemoryUpdateHandlers(t *testing.T) {
	id := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	db := newHandlerTestDB(t)
	kind := "event"
	missing := false
	_ = db.Callback().Query().After("gorm:query").Register("test:muq", func(d *gorm.DB) {
		if missing {
			return
		}
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			*dest = []memory.Memory{{ID: id, Kind: kind, Status: "active"}}
		case *[]event.Event:
			*dest = []event.Event{{MemoryID: id, Content: "事件"}}
		case *[]rule.Rule:
			*dest = []rule.Rule{{MemoryID: id, Content: "规则"}}
		case *[]entity.Entity:
			name := "张三"
			et := "person"
			*dest = []entity.Entity{{MemoryID: id, NodeType: "entity", EntityType: &et, Name: &name}}
		case *entity.Entity:
			name := "张三"
			et := "person"
			*dest = entity.Entity{MemoryID: id, NodeType: "entity", EntityType: &et, Name: &name}
		}
	})
	_ = db.Callback().Update().After("gorm:update").Register("test:muu", func(d *gorm.DB) { d.RowsAffected = 1 })

	router := newHandlerTestRouter(t, db, nil)

	for _, tc := range []struct {
		curKind, path, body string
	}{
		{"event", "/api/app/events/" + id.String(), `{"content":"更新事件"}`},
		{"event", "/api/app/events/batch", `{"items":[{"id":"` + id.String() + `","content":"更新事件"}]}`},
		{"rule", "/api/app/rules/" + id.String(), `{"content":"更新规则"}`},
		{"rule", "/api/app/rules/batch", `{"items":[{"id":"` + id.String() + `","content":"更新规则"}]}`},
		{"entity", "/api/app/entities/" + id.String(), `{"name":"李四"}`},
		{"entity", "/api/app/entities/batch", `{"items":[{"id":"` + id.String() + `","name":"李四"}]}`},
	} {
		kind = tc.curKind
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("PATCH", tc.path, strings.NewReader(tc.body)))
		var resp struct {
			Code int `json:"code"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || w.Code != 200 || resp.Code != 0 {
			t.Fatalf("PATCH %s 失败: HTTP %d %s, err=%v", tc.path, w.Code, w.Body, err)
		}
	}

	// 错误码检查：PATCH status=deleted -> 100001；kind 不匹配 -> 200003；缺失 -> 200001
	wDel := httptest.NewRecorder()
	router.ServeHTTP(wDel, httptest.NewRequest("PATCH", "/api/app/events/"+id.String(), strings.NewReader(`{"status":"deleted"}`)))
	var resDel struct{ Code int }
	if _ = json.Unmarshal(wDel.Body.Bytes(), &resDel); resDel.Code != 100001 {
		t.Fatalf("status=deleted 期望 100001, got %s", wDel.Body)
	}

	kind = "rule"
	wKind := httptest.NewRecorder()
	router.ServeHTTP(wKind, httptest.NewRequest("PATCH", "/api/app/events/"+id.String(), strings.NewReader(`{"content":"x"}`)))
	var resKind struct{ Code int }
	if _ = json.Unmarshal(wKind.Body.Bytes(), &resKind); resKind.Code != 200003 {
		t.Fatalf("kind mismatch 期望 200003, got %s", wKind.Body)
	}

	missing = true
	wMiss := httptest.NewRecorder()
	router.ServeHTTP(wMiss, httptest.NewRequest("PATCH", "/api/app/rules/"+id.String(), strings.NewReader(`{"content":"x"}`)))
	var resMiss struct{ Code int }
	if _ = json.Unmarshal(wMiss.Body.Bytes(), &resMiss); resMiss.Code != 200001 {
		t.Fatalf("缺失期望 200001, got %s", wMiss.Body)
	}
}
