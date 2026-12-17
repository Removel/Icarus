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

func TestChannelCreateHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(response.ErrorMiddleware())
	NewChannelCreateHandler(service.NewChannelCreateService(nil, nil, new(testGraphWriter), 5000000000)).RegisterRoutes(router.Group("/api/app"))

	for _, tc := range []struct {
		path, body   string
		code         int
		stage, field string
	}{
		{"/api/app/channels", `{"name":"工作","description":"工作记忆"}`, 900002, "begin", ""},
		{"/api/app/channels/batch", `{"items":[{"name":"工作","description":"工作记忆"}]}`, 900002, "begin", ""},
		{"/api/app/channels", ``, 100002, "decode", ""},
		{"/api/app/channels", `{"name":"工作","description":"工作记忆","status":"deleted"}`, 100003, "decode", "status"},
		{"/api/app/channels", `{"name":" ","description":"工作记忆"}`, 100001, "validate", "name"},
		{"/api/app/channels/batch", `{"items":[{"name":"工作","description":"1"},{"name":"工作","description":"2"}]}`, 100005, "validate", "items[1].name"},
		{"/api/app/channels/batch", `{"items":[{"name":"工作","description":"1"},{"name":123,"description":"2"}]}`, 100003, "decode", "items[1].name"},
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
			result.Error.Issues[0].ObjectType != "channel" || result.Error.Issues[0].Path != tc.field {
			t.Fatalf("%s (%s): HTTP %d %s, err=%v", tc.path, tc.body, writer.Code, writer.Body, err)
		}
	}
}
