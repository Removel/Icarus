package main

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestRouteGroups(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	registerRoutes(router, nil)
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"GET", "/api/domain/memories", "", 200},
		{"GET", "/api/domain/events", "", 200},
		{"POST", "/api/app/events", `{"content":"事件","importance":0,"source_trust":1,"source":"conversation","decay_days":null}`, 200},
		{"POST", "/api/app/events/batch", `{"items":[]}`, 200},
		{"GET", "/api/domain/rules", "", 200},
		{"POST", "/api/app/rules", `{"content":"先给结论","importance":0,"source_trust":1,"source":"conversation","decay_days":null}`, 200},
		{"POST", "/api/app/rules/batch", `{"items":[]}`, 200},
		{"GET", "/api/domain/entities", "", 200},
		{"POST", "/api/app/entities", `{"node_type":"entity","entity_type":"person","name":"张三","tier":"long","importance":0,"source_trust":1,"source":"conversation","decay_days":null}`, 200},
		{"POST", "/api/app/entities/batch", `{"items":[]}`, 200},
		{"GET", "/entities", "", 404},
		{"GET", "/rules", "", 404},
		{"GET", "/events", "", 404},
		{"GET", "/memories", "", 404},
		{"GET", "/api/app/events", "", 404},
	} {
		writer := httptest.NewRecorder()
		router.ServeHTTP(writer, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
		if writer.Code != tc.status {
			t.Fatalf("%s %s: %d %s", tc.method, tc.path, writer.Code, writer.Body)
		}
	}
}
