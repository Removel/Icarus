package entity

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func TestEntityHandlerRoutes(t *testing.T) {
	id := uuid.MustParse("0194abcd-0000-7000-8000-000000000001")
	ids, err := parseIDs([]string{id.String(), strings.ToUpper(id.String())})
	if err != nil || len(ids) != 1 {
		t.Fatalf("UUID 去重失败: %v %v", ids, err)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	NewEntityHandler(nil, nil, nil, nil).RegisterRoutes(router)
	for _, req := range []struct {
		method, path, body string
		code               int
	}{
		{"POST", "/entities", `{"memory_id":"` + id.String() + `","node_type":"attribute","attr_key":"x","attr_value":false}`, 900002},
		{"GET", "/entities/" + id.String(), "", 900002},
		{"GET", "/entities", "", 900002},
		{"GET", "/entities?ids=" + id.String() + "&ids=" + strings.ToUpper(id.String()), "", 900002},
		{"PATCH", "/entities/" + id.String(), `{"attr_value":0}`, 900002},
		{"DELETE", "/entities/" + id.String(), "", 900002},
		{"POST", "/entities/batch", `{"items":[{"memory_id":"` + id.String() + `","node_type":"entity"}]}`, 900002},
		{"PATCH", "/entities/batch", `{"items":[{"id":"` + id.String() + `","name":"x"}]}`, 900002},
		{"DELETE", "/entities/batch", `{"ids":["` + id.String() + `"]}`, 900002},
		{"POST", "/entities/batch", `{"items":[]}`, 100001},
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
