package handler

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/service"
	"github.com/gin-gonic/gin"
)

func TestEventCreateHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	NewEventCreateHandler(service.NewEventCreateService(nil, nil, nil, new(testGraphWriter), 5000000000, testEmbedder{})).RegisterRoutes(router.Group("/api/app"))
	const body = `{"content":"完整事件","importance":0,"source_trust":1,"source":"conversation","decay_days":null}`
	for _, tc := range []struct {
		path, body   string
		code         int
		stage, field string
	}{
		{"/api/app/events", body, 900002, "begin", ""},
		{"/api/app/events/batch", `{"items":[` + body + `]}`, 900002, "begin", ""},
		{"/api/app/events", `{"content":"事件","importance":0,"source_trust":1,"source":"conversation"}`, 100001, "validate", "decay_days"},
		{"/api/app/events/batch", `{"items":[` + body + `,{"content":" "}]}`, 100001, "validate", "items[1].content"},
		{"/api/app/events", `{`, 100003, "decode", ""},
		{"/api/app/events", body + ` {}`, 100003, "decode", ""},
		{"/api/app/events", strings.TrimSuffix(body, "}") + `,"kind":"rule"}`, 100003, "decode", "kind"},
		{"/api/app/events/batch", `{"items":[` + body + `,` + strings.Replace(body, `"importance":0`, `"importance":"high"`, 1) + `]}`, 100003, "decode", "items[1].importance"},
		{"/api/app/events/batch", `{"items":[` + body + `,` + strings.TrimSuffix(body, "}") + `,"kind":"rule"}]}`, 100003, "decode", "items[1].kind"},
	} {
		request := httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body))
		request.Header.Set("Content-Type", "application/json")
		writer := httptest.NewRecorder()
		router.ServeHTTP(writer, request)
		var result struct {
			Code  int `json:"code"`
			Data  any `json:"data"`
			Error struct {
				Stage  string `json:"stage"`
				Issues []struct {
					Path  string `json:"path"`
					Index *int   `json:"index"`
				} `json:"issues"`
			} `json:"error"`
		}
		if err := json.Unmarshal(writer.Body.Bytes(), &result); err != nil || writer.Code != 200 || result.Code != tc.code || result.Data != nil || result.Error.Stage != tc.stage {
			t.Fatalf("%s: HTTP %d %s, %v", tc.path, writer.Code, writer.Body, err)
		}
		if tc.field != "" && (len(result.Error.Issues) == 0 || result.Error.Issues[0].Path != tc.field) {
			t.Fatalf("未定位具体字段: %s", writer.Body)
		}
		if strings.HasPrefix(tc.field, "items[1].") && (result.Error.Issues[0].Index == nil || *result.Error.Issues[0].Index != 1) {
			t.Fatalf("未定位批量错误所在对象: %s", writer.Body)
		}
	}
}
