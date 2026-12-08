package handler

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/service"
	"github.com/gin-gonic/gin"
)

func TestRuleCreateHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	NewRuleCreateHandler(service.NewRuleCreateService(nil, nil, nil, new(testGraphWriter), 5000000000, testEmbedder{})).RegisterRoutes(router.Group("/api/app"))
	const body = `{"content":"先给结论","importance":0,"source_trust":1,"source":"conversation","decay_days":null}`
	for _, tc := range []struct {
		path, body   string
		code         int
		stage, field string
	}{
		{"/api/app/rules", body, 900002, "begin", ""},
		{"/api/app/rules/batch", `{"items":[` + body + `]}`, 900002, "begin", ""},
		{"/api/app/rules", strings.Replace(body, `"content":"先给结论"`, `"content":" "`, 1), 100001, "validate", "content"},
		{"/api/app/rules/batch", `{"items":[` + body + `,{"content":" "}]}`, 100001, "validate", "items[1].content"},
		{"/api/app/rules/batch", `{"items":[` + body + `,{"condition":123}]}`, 100003, "decode", "items[1].condition"},
		{"/api/app/rules", strings.TrimSuffix(body, "}") + `,"tier":"short"}`, 100003, "decode", "tier"},
	} {
		writer := httptest.NewRecorder()
		router.ServeHTTP(writer, httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body)))
		var result struct {
			Code  int             `json:"code"`
			Data  any             `json:"data"`
			Error dto.CreateError `json:"error"`
		}
		if err := json.Unmarshal(writer.Body.Bytes(), &result); err != nil || writer.Code != 200 || result.Code != tc.code || result.Data != nil || result.Error.Stage != tc.stage || len(result.Error.Issues) == 0 || result.Error.Issues[0].ObjectType != "rule" || result.Error.Issues[0].Path != tc.field {
			t.Fatalf("%s: HTTP %d %s, %v", tc.path, writer.Code, writer.Body, err)
		}
		if strings.HasPrefix(tc.field, "items[1].") && (result.Error.Issues[0].Index == nil || *result.Error.Issues[0].Index != 1) {
			t.Fatalf("必须定位具体规则: %s", writer.Body)
		}
	}
}
