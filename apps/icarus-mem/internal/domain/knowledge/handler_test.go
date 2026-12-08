package knowledge

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func TestKnowledgeHandlerRoutes(t *testing.T) {
	id := uuid.New()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	NewKnowledgeHandler(nil, nil, nil, nil).RegisterRoutes(router)
	for _, tc := range []struct {
		method, url, body string
		code              int
	}{
		{"GET", "/knowledge", "", 900002},
		{"GET", "/knowledge/" + id.String(), "", 900002},
		{"GET", "/knowledge?limit=101", "", 100001},
		{"PATCH", "/knowledge/" + id.String(), `{}`, 100001},
		{"PATCH", "/knowledge/" + id.String(), `{"tags":null}`, 100001},
		{"PATCH", "/knowledge/" + id.String(), `{"title":0}`, 100001},
		{"PATCH", "/knowledge/" + id.String(), `{"title":"新标题","memory_id":"` + id.String() + `"}`, 100001},
		{"PATCH", "/knowledge/batch", `{"items":[{"id":"` + id.String() + `","title":"新标题"}]}`, 900002},
		{"DELETE", "/knowledge/batch", `{"ids":["` + id.String() + `"]}`, 900002},
	} {
		request := httptest.NewRequest(tc.method, tc.url, strings.NewReader(tc.body))
		request.Header.Set("Content-Type", "application/json")
		writer := httptest.NewRecorder()
		router.ServeHTTP(writer, request)
		var result struct {
			Code int `json:"code"`
		}
		if err := json.Unmarshal(writer.Body.Bytes(), &result); err != nil || writer.Code != 200 || result.Code != tc.code {
			t.Fatalf("%s %s: %s (%v)", tc.method, tc.url, writer.Body.String(), err)
		}
	}
}
