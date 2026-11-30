package response

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestResponses(t *testing.T) {
	tests := []struct {
		name string
		send func(*gin.Context)
		want map[string]any
	}{
		{
			name: "成功返回数据",
			send: func(c *gin.Context) {
				Success(c, gin.H{"id": "memory-1"})
			},
			want: map[string]any{
				"code": float64(0), "message": "success", "data": map[string]any{"id": "memory-1"},
			},
		},
		{
			name: "无数据成功保留null字段",
			send: func(c *gin.Context) { Success(c, nil) },
			want: map[string]any{"code": float64(0), "message": "success", "data": nil},
		},
		{
			name: "业务失败仍返回HTTP200",
			send: func(c *gin.Context) { Fail(c, 1001, "参数错误") },
			want: map[string]any{"code": float64(1001), "message": "参数错误", "data": nil},
		},
		{
			name: "可选错误详情不改变业务码和null数据",
			send: func(c *gin.Context) { FailWithDetails(c, 100001, "参数错误", map[string]any{"stage": "validate"}) },
			want: map[string]any{"code": float64(100001), "message": "参数错误", "data": nil, "error": map[string]any{"stage": "validate"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			tt.send(ctx)

			if recorder.Code != http.StatusOK {
				t.Fatalf("HTTP 状态码 = %d，期望 200", recorder.Code)
			}
			if got := recorder.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
				t.Fatalf("Content-Type = %q，期望 JSON", got)
			}
			var body map[string]any
			if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
				t.Fatalf("解析响应: %v", err)
			}
			if !reflect.DeepEqual(body, tt.want) {
				t.Fatalf("响应 = %#v，期望 %#v", body, tt.want)
			}
		})
	}
}
