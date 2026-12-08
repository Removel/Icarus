package rule

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func TestRuleHandlerRoutes(t *testing.T) {
	id := uuid.MustParse("0194abcd-0000-7000-8000-000000000001")
	ids, err := parseIDs([]string{id.String(), strings.ToUpper(id.String())})
	if err != nil || len(ids) != 1 {
		t.Fatal("UUID 应按解析值去重")
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	NewRuleHandler(nil, nil, nil, nil).RegisterRoutes(router)
	for _, req := range []struct {
		method, path, body string
		code               int
	}{
		{"POST", "/rules", `{"memory_id":"` + id.String() + `","content":"规则"}`, 900002},
		{"GET", "/rules/" + id.String(), "", 900002},
		{"GET", "/rules", "", 900002},
		{"GET", "/rules?ids=" + id.String() + "&ids=" + strings.ToUpper(id.String()), "", 900002},
		{"PATCH", "/rules/" + id.String(), `{"condition":null}`, 900002},
		{"DELETE", "/rules/" + id.String(), "", 900002},
		{"POST", "/rules/batch", `{"items":[{"memory_id":"` + id.String() + `","content":"规则"}]}`, 900002},
		{"PATCH", "/rules/batch", `{"items":[{"id":"` + id.String() + `","content":"规则"}]}`, 900002},
		{"DELETE", "/rules/batch", `{"ids":["` + id.String() + `"]}`, 900002},
		{"POST", "/rules/batch", `{"items":[]}`, 100001},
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
