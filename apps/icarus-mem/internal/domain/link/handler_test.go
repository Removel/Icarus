package link

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func TestLinkHandlerRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	NewLinkHandler(nil, nil, nil, nil).RegisterRoutes(router)
	id := uuid.NewString()
	for _, tc := range []struct {
		method, url, body string
		code              int
	}{
		{"GET", "/links?status=deleted", "", 900002},
		{"GET", "/links?ids=" + id + "&status=deleted", "", 100001},
		{"GET", "/links/00000000-0000-0000-0000-000000000000", "", 100001},
		{"PATCH", "/links/" + id, `{"description":null}`, 100001},
		{"PATCH", "/links/" + id, `{"source_ref":null}`, 900002},
		{"PATCH", "/links/" + id, `{"source_ref":""}`, 900002},
		{"PATCH", "/links/batch", `{"items":[{"id":"` + id + `","status":"archived"}]}`, 900002},
		{"POST", "/links/batch", `{"items":[]}`, 100001},
		{"DELETE", "/links/" + id, "", 900002},
		{"DELETE", "/links/" + id + "/hard", "", 900002},
		{"DELETE", "/links/batch/hard", `{"ids":["` + id + `"]}`, 900002},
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
