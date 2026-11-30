// Package utils 提供创建用例共用的事务工具，不负责具体对象的字段策略或副表实现。
package utils

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

// UnavailableCreate 返回缺少创建依赖时的未写入错误。
func UnavailableCreate(objectType string) *dto.CreateError {
	return &dto.CreateError{
		Stage: "begin", Outcome: "not_applied", Cause: gorm.ErrInvalidDB,
		Issues: []dto.CreateIssue{{ObjectType: objectType, Path: "", Reason: "未配置创建所需的数据库或领域服务"}},
	}
}

// WriteCreate 统一主表与副表双写的事务生命周期。
// 调用方须先完成整批校验，writeDetail 必须复用收到的 tx，不自行提交或回滚。
// metadata 中生成的身份写回原切片，供调用方组合响应。
func WriteCreate(ctx context.Context, db *gorm.DB, memoryService *memory.MemoryService, objectType string, metadata []memory.Memory, batch bool, writeDetail func(*gorm.DB, int, uuid.UUID) error) error {
	if db == nil || memoryService == nil {
		return UnavailableCreate(objectType)
	}
	tx := db.WithContext(ctx).Begin()
	if tx.Error != nil {
		return &dto.CreateError{
			Stage: "begin", Outcome: "not_applied", Cause: tx.Error,
			Issues: []dto.CreateIssue{{ObjectType: objectType, Path: "", Reason: "无法开启创建事务"}},
		}
	}
	closed := false
	defer func() {
		if !closed {
			tx.Rollback()
		}
	}()
	ids := func() []uuid.UUID {
		result := make([]uuid.UUID, 0, len(metadata))
		for _, item := range metadata {
			if item.ID != uuid.Nil {
				result = append(result, item.ID)
			}
		}
		return result
	}
	writeFailure := func(stage string, i int, cause error) error {
		issue := dto.CreateIssue{ObjectType: objectType, Path: "", Reason: "记忆元数据写入失败", Suggestion: "根据业务码检查冲突或存储状态后重新提交整组请求"}
		if stage != "write_memory" {
			issue.Reason = objectType + " 副表写入失败"
		}
		if batch {
			issue.Index = &i
			issue.Path = fmt.Sprintf("items[%d]", i)
		}
		failure := &dto.CreateError{Stage: stage, Outcome: "rolled_back", Issues: []dto.CreateIssue{issue}, Cause: cause}
		if err := tx.Rollback().Error; err != nil {
			failure.Outcome = "unknown"
			failure.Cause = errors.Join(cause, err)
			failure.IDs = ids()
			failure.Issues[0].Suggestion = "回滚结果无法确认；先按返回的 ID 核对数据库，勿直接重复创建"
		}
		closed = true
		return failure
	}
	for i := range metadata {
		if err := memoryService.Create(ctx, tx, &metadata[i]); err != nil {
			return writeFailure("write_memory", i, err)
		}
		if err := writeDetail(tx, i, metadata[i].ID); err != nil {
			return writeFailure("write_"+objectType, i, err)
		}
	}
	if err := tx.Commit().Error; err != nil {
		return &dto.CreateError{
			Stage: "commit", Outcome: "unknown", IDs: ids(), Cause: err,
			Issues: []dto.CreateIssue{{ObjectType: objectType, Path: "", Reason: "事务提交结果无法确认", Suggestion: "先按返回的 ID 核对数据库，勿直接重复创建"}},
		}
	}
	closed = true
	return nil
}
