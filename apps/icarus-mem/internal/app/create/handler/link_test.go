package handler

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/service"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

func TestLinkCreateHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(response.ErrorMiddleware())
	NewLinkCreateHandler(service.NewLinkCreateService(nil, nil, nil, nil, new(testGraphWriter), 5000000000)).RegisterRoutes(router.Group("/api/app"))

	valid := `{"from_kind":"memory","from_ref":"01900000-0000-7000-8000-000000000001","to_kind":"channel","to_ref":"01900000-0000-7000-8000-000000000002","category":"membership","description":"归属","source":"conversation"}`
	selfLoop := `{"from_kind":"memory","from_ref":"01900000-0000-7000-8000-000000000001","to_kind":"memory","to_ref":"01900000-0000-7000-8000-000000000001","category":"related","description":"自环","source":"conversation"}`

	for _, tc := range []struct {
		path, body   string
		code         int
		stage, field string
	}{
		{"/api/app/links", valid, 900002, "begin", ""},
		{"/api/app/links/batch", `{"items":[` + valid + `]}`, 900002, "begin", ""},
		{"/api/app/links", ``, 100002, "decode", ""},
		{"/api/app/links", strings.TrimSuffix(valid, "}") + `,"status":"active"}`, 100003, "decode", "status"},
		{"/api/app/links", selfLoop, 100001, "validate", "to_ref"},
		{"/api/app/links/batch", `{"items":[` + valid + `,` + valid + `]}`, 100005, "validate", "items[1]"},
		{"/api/app/links/batch", `{"items":[` + valid + `,` + strings.Replace(valid, `"membership"`, `123`, 1) + `]}`, 100003, "decode", "items[1].category"},
	} {
		writer := httptest.NewRecorder()
		router.ServeHTTP(writer, httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body)))
		var result struct {
			Code  int             `json:"code"`
			Data  any             `json:"data"`
			Error dto.CreateError `json:"error"`
		}
		if err := json.Unmarshal(writer.Body.Bytes(), &result); err != nil || writer.Code != 200 || result.Code != tc.code || result.Data != nil ||
			result.Error.Stage != tc.stage || len(result.Error.Issues) == 0 ||
			result.Error.Issues[0].ObjectType != "link" || result.Error.Issues[0].Path != tc.field {
			t.Fatalf("%s (%s): HTTP %d %s, err=%v", tc.path, tc.body, writer.Code, writer.Body, err)
		}
	}
}
