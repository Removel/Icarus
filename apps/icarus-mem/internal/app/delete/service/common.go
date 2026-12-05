// Package service 编排 memory、channel、link 的软删除与硬删除事务及文档补偿。
package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/delete/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
)

func unavailableDelete(objectType, reason string) error {
	det := &dto.DeleteError{
		Stage: "begin", Outcome: "not_applied", Cause: gorm.ErrInvalidDB,
		Issues: []dto.DeleteIssue{{
			ObjectType: objectType,
			Reason:     reason,
			Suggestion: "确认数据库与存储配置可用后重试",
		}},
	}
	return apperr.WithDetails(apperr.New(apperr.CodeServiceUnavailable, "未配置数据服务", gorm.ErrInvalidDB), det)
}

func validateBatchIDsCount(objectType string, ids []uuid.UUID) error {
	if len(ids) == 0 || len(ids) > 100 {
		det := &dto.DeleteError{
			Stage: "validate", Outcome: "not_applied", Cause: gorm.ErrInvalidData,
			Issues: []dto.DeleteIssue{{
				ObjectType: objectType, Path: "ids",
				Reason:     "批量删除必须提供 1 到 100 个 ID",
				Suggestion: "调整请求 ID 数量后重试",
			}},
		}
		return apperr.WithDetails(apperr.New(apperr.CodeInvalidArgument, "参数错误", gorm.ErrInvalidData), det)
	}
	return nil
}

func chunkUUIDs(ids []uuid.UUID, size int) [][]uuid.UUID {
	if len(ids) == 0 {
		return nil
	}
	chunks := make([][]uuid.UUID, 0, (len(ids)+size-1)/size)
	for start := 0; start < len(ids); start += size {
		end := start + size
		if end > len(ids) {
			end = len(ids)
		}
		chunks = append(chunks, ids[start:end])
	}
	return chunks
}

func missingIDIssues(objectType string, ids []uuid.UUID, found map[uuid.UUID]bool) []dto.DeleteIssue {
	issues := make([]dto.DeleteIssue, 0)
	for i, id := range ids {
		if found[id] {
			continue
		}
		idx := i
		issues = append(issues, dto.DeleteIssue{
			ObjectType: objectType,
			Index:      &idx,
			Path:       fmt.Sprintf("ids[%d]", i),
			Reason:     fmt.Sprintf("%s 记录不存在", objectType),
			Suggestion: "核对目标 ID 是否存在或已被硬删除",
		})
	}
	return issues
}

func notFoundDeleteError(objectType string, notFoundCode int, outcome string, issues []dto.DeleteIssue) error {
	msg := "资源不存在"
	if notFoundCode == apperr.CodeMemoryNotFound {
		msg = "记忆不存在"
	}
	det := &dto.DeleteError{
		Stage: "validate", Outcome: outcome, Issues: issues, Cause: gorm.ErrRecordNotFound,
	}
	return apperr.WithDetails(apperr.New(notFoundCode, msg, gorm.ErrRecordNotFound), det)
}

func extractIncidentLinks(links []link.Link) ([]uuid.UUID, []dto.BrokenEvolutionLink) {
	linkIDs := make([]uuid.UUID, 0, len(links))
	broken := make([]dto.BrokenEvolutionLink, 0)
	for _, item := range links {
		linkIDs = append(linkIDs, item.ID)
		if item.Category == "evolution" {
			broken = append(broken, dto.BrokenEvolutionLink{
				ID:          item.ID,
				FromRef:     item.FromRef,
				ToRef:       item.ToRef,
				Description: item.Description,
			})
		}
	}
	return linkIDs, broken
}

func deleteFailureDetails(err error) *dto.DeleteError {
	var existing *dto.DeleteError
	if errors.As(err, &existing) {
		return existing
	}
	var structured *apperr.Error
	if errors.As(err, &structured) {
		if det, ok := structured.Details.(*dto.DeleteError); ok && det != nil {
			return det
		}
	}
	return nil
}

func runDeleteTx(
	ctx context.Context,
	db *gorm.DB,
	objectType string,
	collectIDs func() []uuid.UUID,
	fn func(tx *gorm.DB) error,
) error {
	tx := db.WithContext(ctx).Begin()
	if tx.Error != nil {
		det := &dto.DeleteError{
			Stage: "begin", Outcome: "not_applied", Cause: tx.Error,
			Issues: []dto.DeleteIssue{{ObjectType: objectType, Reason: "无法开启删除事务"}},
		}
		return apperr.WithDetails(tx.Error, det)
	}
	closed := false
	defer func() {
		if !closed {
			_ = tx.Rollback().Error
		}
	}()

	if err := fn(tx); err != nil {
		rbErr := tx.Rollback().Error
		closed = true
		existing := deleteFailureDetails(err)
		if existing != nil {
			if rbErr != nil {
				existing.Outcome = "unknown"
				existing.IDs = collectIDs()
				existing.Cause = errors.Join(existing.Cause, rbErr)
			} else {
				existing.Outcome = "rolled_back"
			}
			return err
		}
		det := &dto.DeleteError{
			Stage: "delete_" + objectType, Outcome: "rolled_back", Cause: err,
			Issues: []dto.DeleteIssue{{ObjectType: objectType, Reason: objectType + " 删除失败"}},
		}
		if rbErr != nil {
			det.Outcome = "unknown"
			det.IDs = collectIDs()
			det.Cause = errors.Join(err, rbErr)
		}
		return apperr.WithDetails(err, det)
	}

	if err := tx.Commit().Error; err != nil {
		closed = true
		det := &dto.DeleteError{
			Stage: "commit", Outcome: "unknown", IDs: collectIDs(), Cause: err,
			Issues: []dto.DeleteIssue{{
				ObjectType: objectType,
				Reason:     "删除事务提交结果无法确认",
				Suggestion: "先按返回的 ID 核对数据库状态，再决定是否重试",
			}},
		}
		return apperr.WithDetails(err, det)
	}
	closed = true
	return nil
}

func copyUUIDs(src []uuid.UUID) []uuid.UUID {
	out := make([]uuid.UUID, len(src))
	copy(out, src)
	return out
}
