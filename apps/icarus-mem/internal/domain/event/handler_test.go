package event

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
)

func TestEventHandlerRoutes(t *testing.T) {
	id := uuid.MustParse("0194abcd-0000-7000-8000-000000000001")
	ids, err := parseIDs([]string{id.String(), strings.ToUpper(id.String())})
	if err != nil || len(ids) != 1 {
		t.Fatal("UUID 应按解析值去重")
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	NewEventHandler(nil, nil, nil, nil).RegisterRoutes(router)
	for _, req := range []struct {
		method, path, body string
		code               int
	}{
		{"POST", "/events", `{"memory_id":"` + id.String() + `","content":"事件"}`, 900002},
		{"GET", "/events/" + id.String(), "", 900002},
		{"GET", "/events", "", 900002},
		{"GET", "/events?ids=" + id.String() + "&ids=" + strings.ToUpper(id.String()), "", 900002},
		{"PATCH", "/events/" + id.String(), `{"time_range":null}`, 900002},
		{"DELETE", "/events/" + id.String(), "", 900002},
		{"POST", "/events/batch", `{"items":[{"memory_id":"` + id.String() + `","content":"事件"}]}`, 900002},
		{"PATCH", "/events/batch", `{"items":[{"id":"` + id.String() + `","content":"事件"}]}`, 900002},
		{"DELETE", "/events/batch", `{"ids":["` + id.String() + `"]}`, 900002},
		{"POST", "/events/batch", `{"items":[]}`, 100001},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(req.method, req.path, strings.NewReader(req.body))
		r.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, r)
		var result struct {
			Code int `json:"code"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if w.Code != 200 || result.Code != req.code {
			t.Fatalf("%s %s: %d %s", req.method, req.path, w.Code, w.Body.String())
		}
	}
}

func testDomainWrite(_ context.Context, _ func() []uuid.UUID, write func() error) error {
	return write()
}

func TestCreateUsesInjectedObjectWrite(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	called := false
	run := func(_ context.Context, ids func() []uuid.UUID, _ func() error) error {
		called = true
		if len(ids()) != 1 {
			t.Fatal("遗漏目标身份")
		}
		return apperr.New(900005, "已保存", nil)
	}
	NewEventHandler(NewEventService(nil), run, testDomainWrite, testDomainWrite).RegisterRoutes(r)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("POST", "/events", strings.NewReader(`{"memory_id":"01900000-0000-7000-8000-000000000001","content":"事件"}`)))
	if !called || !strings.Contains(w.Body.String(), "900005") {
		t.Fatalf("写入口没有进入对象编排: %s", w.Body.String())
	}
}
