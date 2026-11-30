package event

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func TestEventHandlerRoutes(t *testing.T) {
	id := uuid.MustParse("0194abcd-0000-7000-8000-000000000001")
	ids, err := parseIDs([]string{id.String(), strings.ToUpper(id.String())})
	if err != nil || len(ids) != 1 {
		t.Fatal("UUID 应按解析值去重")
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	NewEventHandler(nil).RegisterRoutes(router)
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
