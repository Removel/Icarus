package response

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func TestServiceFailureWithDetails(t *testing.T) {
	resolvedDetails := map[string]any{"stage": "write"}
	explicitDetails := map[string]any{"field": "title"}
	tests := []struct {
		name        string
		err         error
		details     any
		wantCode    int
		wantMessage string
		wantDetails any
		wantLogged  bool
	}{
		{"旧未知数据库错误仍返回900004", errors.New("SELECT secret; postgres://user:password@host"), nil, CodeDatabaseError, "数据存储服务异常", nil, true},
		{"旧不存在错误保留领域码", fmt.Errorf("查询失败: %w", gorm.ErrRecordNotFound), nil, 200001, "资源不存在", nil, false},
		{"旧参数错误", gorm.ErrEmptySlice, nil, CodeInvalidArgument, "参数错误", nil, false},
		{"旧缺失数据库配置", gorm.ErrInvalidDB, nil, CodeServiceUnavailable, "未配置数据服务", nil, false},
		{"旧约束冲突", gorm.ErrForeignKeyViolated, nil, CodeResourceConflict, "资源冲突", nil, false},
		{"旧上下文取消", context.Canceled, nil, CodeOperationTimeout, "操作超时或已取消", nil, false},
		{"文档存储错误记录内部原因", apperr.WithDetails(fmt.Errorf("/secret/wiki git output: %w", apperr.ErrDocumentStore), resolvedDetails), nil, CodeDocumentStoreError, "知识文档存储异常", resolvedDetails, true},
		{"图存储错误记录内部原因", apperr.WithDetails(fmt.Errorf("falkordb://:pass@127.0.0.1:16379: %w", apperr.ErrGraphStore), resolvedDetails), nil, CodeGraphStoreError, "关系查询服务异常", resolvedDetails, true},
		{"结构化内部错误", apperr.New(apperr.CodeInternalError, "", errors.New("/secret/wiki")), nil, CodeInternalError, "服务内部错误", nil, true},
		{"采用结构化详情", apperr.WithDetails(apperr.ErrDocumentConflict, resolvedDetails), nil, CodeResourceConflict, "资源冲突", resolvedDetails, false},
		{"显式详情优先", apperr.WithDetails(apperr.ErrDocumentConflict, resolvedDetails), explicitDetails, CodeResourceConflict, "资源冲突", explicitDetails, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ServiceFailureWithDetails(ctx, tt.err, 200001, tt.details)
			want := map[string]any{"code": float64(tt.wantCode), "message": tt.wantMessage, "data": nil}
			if tt.wantDetails != nil {
				want["error"] = tt.wantDetails
			}
			assertJSONResponse(t, recorder, want)
			if (len(ctx.Errors) > 0) != tt.wantLogged {
				t.Fatalf("错误记录 = %v，期望记录 = %v", ctx.Errors, tt.wantLogged)
			}
			if tt.wantLogged && ctx.Errors.Last().Err != tt.err {
				t.Fatal("未保留原始内部错误")
			}
		})
	}
}

func TestWrapAndErrorMiddleware(t *testing.T) {
	tests := []struct {
		name       string
		handler    func(*gin.Context) error
		want       map[string]any
		wantErrors int
	}{
		{"成功响应不受影响", func(c *gin.Context) error { Success(c, gin.H{"id": "knowledge-1"}); return nil }, map[string]any{"code": float64(0), "message": "success", "data": map[string]any{"id": "knowledge-1"}}, 0},
		{"返回错误使用通用不存在码", func(c *gin.Context) error { return gorm.ErrRecordNotFound }, map[string]any{"code": float64(100004), "message": "资源不存在", "data": nil}, 1},
		{"错误详情由中间件渲染", func(c *gin.Context) error {
			return apperr.WithDetails(apperr.ErrDocumentTooLarge, gin.H{"field": "file"})
		}, map[string]any{"code": float64(100001), "message": "参数错误", "data": nil, "error": map[string]any{"field": "file"}}, 1},
		{"未知内部错误不泄露诊断", func(c *gin.Context) error { return errors.New("SELECT password FROM /private/wiki") }, map[string]any{"code": float64(900004), "message": "数据存储服务异常", "data": nil}, 1},
		{"只处理最后一个错误", func(c *gin.Context) error { _ = c.Error(gorm.ErrRecordNotFound); return apperr.ErrDocumentConflict }, map[string]any{"code": float64(100005), "message": "资源冲突", "data": nil}, 2},
		{"旧失败响应不重复写入", func(c *gin.Context) error { ServiceFailure(c, errors.New("旧数据库故障"), 100004); return nil }, map[string]any{"code": float64(900004), "message": "数据存储服务异常", "data": nil}, 1},
		{"已写成功后返回错误不覆盖响应", func(c *gin.Context) error { Success(c, nil); return apperr.ErrDocumentStore }, map[string]any{"code": float64(0), "message": "success", "data": nil}, 1},
		{"无错误无响应时不补写JSON", func(c *gin.Context) error { return nil }, nil, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router := gin.New()
			router.Use(ErrorMiddleware())
			var ctx *gin.Context
			router.GET("/", Wrap(func(c *gin.Context) error { ctx = c; return tt.handler(c) }))
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
			if tt.want == nil {
				if recorder.Body.Len() != 0 {
					t.Fatalf("无错误不应写响应: %s", recorder.Body.String())
				}
			} else {
				assertJSONResponse(t, recorder, tt.want)
			}
			if len(ctx.Errors) != tt.wantErrors {
				t.Fatalf("错误数量 = %d，期望 %d", len(ctx.Errors), tt.wantErrors)
			}
		})
	}
}

func TestRecoveryMiddleware(t *testing.T) {
	for _, written := range []bool{false, true} {
		t.Run(fmt.Sprint(written), func(t *testing.T) {
			var logs bytes.Buffer
			previous := gin.DefaultErrorWriter
			gin.DefaultErrorWriter = &logs
			t.Cleanup(func() { gin.DefaultErrorWriter = previous })
			router := gin.New()
			router.Use(RecoveryMiddleware(), ErrorMiddleware())
			var ctx *gin.Context
			router.GET("/", func(c *gin.Context) {
				ctx = c
				if written {
					Success(c, nil)
				}
				panic("/private/wiki: git command secret output")
			}, func(c *gin.Context) { t.Error("panic 后不应继续执行后续处理器") })
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
			want := map[string]any{"code": float64(900001), "message": "服务内部错误", "data": nil}
			if written {
				want = map[string]any{"code": float64(0), "message": "success", "data": nil}
			}
			assertJSONResponse(t, recorder, want)
			if !ctx.IsAborted() {
				t.Fatal("恢复 panic 后应中止处理链")
			}
			if !strings.Contains(logs.String(), "/private/wiki: git command secret output") || !strings.Contains(logs.String(), "runtime/debug.Stack()") || !strings.Contains(logs.String(), "response_test.go:") {
				t.Fatalf("恢复的 panic 与调用栈必须写入服务端错误日志: %q", logs.String())
			}
		})
	}
}

func assertJSONResponse(t *testing.T, recorder *httptest.ResponseRecorder, want map[string]any) {
	t.Helper()
	if recorder.Code != http.StatusOK || recorder.Header().Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatalf("响应状态或类型不正确: %d %v", recorder.Code, recorder.Header())
	}
	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("必须且只能返回一份 JSON: %v，响应 %s", err, recorder.Body.String())
	}
	if !reflect.DeepEqual(body, want) {
		t.Fatalf("响应 = %#v，期望 %#v", body, want)
	}
}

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
