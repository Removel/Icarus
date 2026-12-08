package channel

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func TestChannelHandlerRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	NewChannelHandler(nil, nil, nil, nil).RegisterRoutes(router)
	id := uuid.NewString()
	for _, tc := range []struct {
		method, url, body string
		code              int
	}{
		{"GET", "/channels", "", 900002},
		{"GET", "/channels?status=archived", "", 900002},
		{"GET", "/channels?ids=" + id + "&ids=" + id, "", 100001},
		{"POST", "/channels", `{"name":"主题","description":"范围"}`, 900002},
		{"POST", "/channels/batch", `{"items":[{"name":"主题","description":"范围"}]}`, 900002},
		{"PATCH", "/channels/" + id, `{}`, 100001},
		{"PATCH", "/channels/" + id, `{"name":0}`, 100001},
		{"PATCH", "/channels/batch", `{"items":[{"id":"` + id + `","status":"deleted"}]}`, 900002},
		{"DELETE", "/channels/batch", `{"ids":["` + id + `"]}`, 900002},
		{"DELETE", "/channels/" + id + "/hard", "", 900002},
		{"DELETE", "/channels/batch/hard", `{"ids":["` + id + `"]}`, 900002},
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
