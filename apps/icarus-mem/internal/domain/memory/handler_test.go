package memory

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func TestMemoryHandlerServiceInjection(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
		code int
	}{
		{"记录不存在", gorm.ErrRecordNotFound, 200001},
		{"存储错误不泄漏内部信息", errors.New("private database details"), 900004},
	} {
		t.Run(tt.name, func(t *testing.T) {
			connection := serviceTestDB(t)
			if err := connection.Callback().Query().Before("gorm:query").Register("test:error", func(tx *gorm.DB) {
				tx.AddError(tt.err)
			}); err != nil {
				t.Fatal(err)
			}
			router := gin.New()
			service := NewMemoryService(NewMemoryRepository(connection))
			NewMemoryHandler(service, nil, nil, nil).RegisterRoutes(router)
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest("GET", "/memories/01900000-0000-7000-8000-000000000001", nil))
			var result struct {
				Code int `json:"code"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if recorder.Code != 200 || result.Code != tt.code || strings.Contains(recorder.Body.String(), "private database details") {
				t.Fatalf("依赖调用或错误映射不正确: HTTP %d, %s", recorder.Code, recorder.Body)
			}
		})
	}
}

func TestMemoryHandlers(t *testing.T) {
	router := gin.New()
	NewMemoryHandler(nil, nil, nil, nil).RegisterRoutes(router)

	const id = "01900000-0000-7000-8000-000000000001"
	const createBody = `{"kind":"event","tier":"short","importance":0,"source_trust":0,"source":"conversation","decay_days":null}`
	tests := []struct {
		method string
		path   string
		body   string
		code   int
	}{
		{"POST", "/memories", createBody, 900002},
		{"GET", "/memories/" + id, "", 900002},
		{"PATCH", "/memories/" + id, `{"importance":0,"decay_days":null}`, 900002},
		{"DELETE", "/memories/" + id, "", 900002},
		{"DELETE", "/memories/" + id + "/hard", "", 900002},
		{"DELETE", "/memories/batch/hard", `{"ids":["` + id + `"]}`, 900002},
		{"POST", "/memories/batch", `{"items":[` + createBody + `]}`, 900002},
		{"GET", "/memories?ids=" + id + "&ids=01900000-0000-7000-8000-000000000002", "", 900002},
		{"PATCH", "/memories/batch", `{"items":[{"id":"` + id + `","importance":0}]}`, 900002},
		{"DELETE", "/memories/batch", `{"ids":["` + id + `"]}`, 900002},
		{"GET", "/memories/invalid-id", "", 100001},
		{"POST", "/memories", `{}`, 100002},
		{"POST", "/memories", `{`, 100003},
	}

	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path+" "+tt.body, func(t *testing.T) {
			request := httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.body))
			request.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)

			var result struct {
				Code int `json:"code"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if recorder.Code != 200 || result.Code != tt.code {
				t.Fatalf("HTTP=%d，响应=%s，期望 HTTP 200、业务码 %d", recorder.Code, recorder.Body, tt.code)
			}
		})
	}
}
