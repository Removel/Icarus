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

func TestEntityCreateHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	NewEntityCreateHandler(service.NewEntityCreateService(nil, nil, nil, new(testGraphWriter), 5000000000, testEmbedder{})).RegisterRoutes(router.Group("/api/app"))
	const metadata = `"tier":"long","importance":0,"source_trust":1,"source":"conversation","decay_days":null`
	const object = `{"node_type":"entity","entity_type":"person","name":"张三",` + metadata + `}`
	const attribute = `{"node_type":"attribute","attr_key":"偏好","attr_value":null,` + metadata + `}`
	for _, tc := range []struct {
		path, body   string
		code         int
		stage, field string
	}{
		{"/api/app/entities", object, 900002, "begin", ""},
		{"/api/app/entities", attribute, 900002, "begin", ""},
		{"/api/app/entities/batch", `{"items":[` + object + `,` + attribute + `]}`, 900002, "begin", ""},
		{"/api/app/entities", strings.Replace(object, `"node_type":"entity"`, `"node_type":"wrong"`, 1), 100001, "validate", "node_type"},
		{"/api/app/entities", strings.TrimSuffix(object, "}") + `,"attr_key":"混入的属性"}`, 100001, "validate", "attr_key"},
		{"/api/app/entities/batch", `{"items":[` + object + `,` + strings.Replace(attribute, `"attr_value":null,`, "", 1) + `]}`, 100001, "validate", "items[1].attr_value"},
		{"/api/app/entities/batch", `{"items":[` + object + `,` + strings.Replace(attribute, `"attr_key":"偏好"`, `"attr_key":123`, 1) + `]}`, 100003, "decode", "items[1].attr_key"},
		{"/api/app/entities", strings.Replace(object, `"tier":"long",`, "", 1), 100001, "validate", "tier"},
	} {
		writer := httptest.NewRecorder()
		router.ServeHTTP(writer, httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body)))
		var result struct {
			Code  int             `json:"code"`
			Data  any             `json:"data"`
			Error dto.CreateError `json:"error"`
		}
		if err := json.Unmarshal(writer.Body.Bytes(), &result); err != nil || writer.Code != 200 || result.Code != tc.code || result.Data != nil || result.Error.Stage != tc.stage || len(result.Error.Issues) == 0 || result.Error.Issues[0].ObjectType != "entity" || result.Error.Issues[0].Path != tc.field {
			t.Fatalf("%s: HTTP %d %s, %v", tc.path, writer.Code, writer.Body, err)
		}
		if strings.HasPrefix(tc.field, "items[1].") && (result.Error.Issues[0].Index == nil || *result.Error.Issues[0].Index != 1) {
			t.Fatalf("必须定位具体实体或属性: %s", writer.Body)
		}
	}
}
