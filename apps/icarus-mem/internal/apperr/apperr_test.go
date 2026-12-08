package apperr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
)

func TestResolveSentinels(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		code     int
		message  string
		internal bool
	}{
		{"记录不存在", gorm.ErrRecordNotFound, 200001, "资源不存在", false},
		{"非法数据", gorm.ErrInvalidData, 100001, "参数错误", false},
		{"空集合", gorm.ErrEmptySlice, 100001, "参数错误", false},
		{"未配置数据库", gorm.ErrInvalidDB, 900002, "未配置数据服务", false},
		{"重复键", gorm.ErrDuplicatedKey, 100005, "资源冲突", false},
		{"外键冲突", gorm.ErrForeignKeyViolated, 100005, "资源冲突", false},
		{"PostgreSQL唯一约束", &pgconn.PgError{Code: "23505", Message: "duplicate key value violates unique constraint"}, 100005, "资源冲突", false},
		{"PostgreSQL外键约束", &pgconn.PgError{Code: "23503", Message: "violates foreign key constraint"}, 100005, "资源冲突", false},
		{"超时", context.DeadlineExceeded, 900003, "操作超时或已取消", false},
		{"取消", context.Canceled, 900003, "操作超时或已取消", false},
		{"文档存储", ErrDocumentStore, 900006, "知识文档存储异常", true},
		{"文档补偿不完整", errors.Join(ErrDocumentStore, ErrCompensationIncomplete), 900006, "知识文档存储异常", true},
		{"取消后文档补偿失败", errors.Join(context.Canceled, ErrDocumentStore, ErrCompensationIncomplete), 900006, "知识文档存储异常", true},
		{"冲突后初始化撤销失败", errors.Join(ErrDocumentConflict, ErrDocumentStore, ErrCompensationIncomplete), 900006, "知识文档存储异常", true},
		{"文档冲突", ErrDocumentConflict, 100005, "资源冲突", false},
		{"文件过大", ErrDocumentTooLarge, 100001, "参数错误", false},
		{"非法路径", ErrInvalidDocumentPath, 100001, "参数错误", false},
		{"图存储", ErrGraphStore, 900005, "关系查询服务异常", true},
		{"图记录不存在", ErrGraphNotFound, 200001, "资源不存在", false},
		{"图冲突", ErrGraphConflict, 100005, "资源冲突", false},
		{"非法图标识符", ErrInvalidGraphIdentifier, 100001, "参数错误", false},
		{"未知错误脱敏", errors.New("SELECT secret FROM /private/wiki; postgres://user:password@host"), 900004, "数据存储服务异常", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, err := range []error{tt.err, fmt.Errorf("内部路径 /private/wiki: %w", tt.err)} {
				code, message, details, internal := Resolve(err, CodeMemoryNotFound)
				if code != tt.code || message != tt.message || details != nil || internal != tt.internal {
					t.Fatalf("Resolve() = (%d, %q, %#v, %v)，期望 (%d, %q, nil, %v)", code, message, details, internal, tt.code, tt.message, tt.internal)
				}
			}
		})
	}
}

func TestResolveStructuredError(t *testing.T) {
	outerDetails := map[string]any{"stage": "validate"}
	tests := []struct {
		name     string
		err      error
		code     int
		message  string
		details  any
		internal bool
	}{
		{"业务文案优先", &Error{Code: CodeResourceConflict, Message: "标题已存在", Details: outerDetails, Cause: gorm.ErrInvalidDB}, 100005, "标题已存在", outerDetails, false},
		{"外部包装保留详情", fmt.Errorf("请求失败: %w", WithDetails(gorm.ErrRecordNotFound, outerDetails)), 200001, "资源不存在", outerDetails, false},
		{"嵌套包装保留外层详情", WithDetails(&Error{Code: CodeDocumentStoreError, Details: "inner", Cause: errors.New("/private/wiki")}, outerDetails), 900006, "知识文档存储异常", outerDetails, true},
		{"零码递归映射", WithDetails(WithDetails(ErrDocumentConflict, "inner"), outerDetails), 100005, "资源冲突", outerDetails, false},
		{"无原因安全兜底", &Error{Details: outerDetails}, 900004, "数据存储服务异常", outerDetails, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, message, details, internal := Resolve(tt.err, CodeMemoryNotFound)
			if code != tt.code || message != tt.message || !reflect.DeepEqual(details, tt.details) || internal != tt.internal {
				t.Fatalf("Resolve() = (%d, %q, %#v, %v)，期望 (%d, %q, %#v, %v)", code, message, details, internal, tt.code, tt.message, tt.details, tt.internal)
			}
		})
	}
}

func TestResolveSafeDefaultMessages(t *testing.T) {
	tests := []struct {
		code     int
		message  string
		internal bool
	}{
		{CodeInvalidArgument, "参数错误", false},
		{CodeMissingArgument, "缺少必要参数", false},
		{CodeInvalidRequestBody, "请求体格式错误", false},
		{CodeResourceNotFound, "资源不存在", false},
		{CodeResourceConflict, "资源冲突", false},
		{CodeMemoryNotFound, "记忆不存在", false},
		{CodeMemoryStateConflict, "当前记忆状态不允许此操作", false},
		{CodeMemoryKindMismatch, "记忆类型不匹配", false},
		{CodeInternalError, "服务内部错误", true},
		{CodeServiceUnavailable, "未配置数据服务", false},
		{CodeOperationTimeout, "操作超时或已取消", false},
		{CodeDatabaseError, "数据存储服务异常", true},
		{CodeGraphStoreError, "关系查询服务异常", true},
		{CodeDocumentStoreError, "知识文档存储异常", true},
		{600099, "服务内部错误", false},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.code), func(t *testing.T) {
			code, message, _, internal := Resolve(New(tt.code, "", errors.New("/secret/wiki: git output")), CodeResourceNotFound)
			if code != tt.code || message != tt.message || internal != tt.internal {
				t.Fatalf("Resolve() = (%d, %q, %v)，期望 (%d, %q, %v)", code, message, internal, tt.code, tt.message, tt.internal)
			}
		})
	}
}

func TestErrorPreservesCause(t *testing.T) {
	err := New(CodeResourceConflict, "文档已存在", ErrDocumentConflict)
	wrapped := WithDetails(err, map[string]any{"field": "title"})
	if err.Error() != "文档已存在" || err.Unwrap() != ErrDocumentConflict || !errors.Is(wrapped, ErrDocumentConflict) {
		t.Fatalf("结构化错误未保留文案或原因: %v", wrapped)
	}
	var structured *Error
	if !errors.As(wrapped, &structured) || structured.Details == nil {
		t.Fatal("错误详情包装无法通过 errors.As 读取")
	}
}

func TestCommittedGraphFailure(t *testing.T) {
	id := uuid.Must(uuid.NewV7())
	err := GraphWriteFailure(errors.New("private connection password"), []uuid.UUID{id}, nil, nil)
	code, message, details, _ := Resolve(err, CodeResourceNotFound)
	payload, _ := json.Marshal(details)
	if code != CodeGraphStoreError || !strings.Contains(message, "PG 已保存") || !strings.Contains(string(payload), id.String()) || strings.Contains(string(payload), "password") {
		t.Fatalf("失败契约不正确: %d %s %s", code, message, payload)
	}
	if d := details.(*WriteResultDetails); d.PGOutcome != "committed" || d.GraphOutcome != "unknown" {
		t.Fatalf("不能声称 PG 回滚或图没执行: %+v", d)
	}
}
