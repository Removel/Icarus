// Package service 编排资源直接更新、文档替换提交与记忆生命周期规则维护。
package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/update/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/util"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/entity"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/rule"
	"gorm.io/datatypes"
)

func unavailableUpdate(objectType, reason string) error {
	det := &dto.UpdateError{
		Stage: "begin", Outcome: "not_applied", Cause: gorm.ErrInvalidDB,
		Issues: []dto.UpdateIssue{{
			ObjectType: objectType,
			Reason:     reason,
			Suggestion: "确认数据库与存储服务配置可用后重试",
		}},
	}
	return apperr.WithDetails(apperr.New(apperr.CodeServiceUnavailable, "未配置数据服务", gorm.ErrInvalidDB), det)
}

func updateFailureDetails(err error) *dto.UpdateError {
	var existing *dto.UpdateError
	if errors.As(err, &existing) {
		return existing
	}
	var structured *apperr.Error
	if errors.As(err, &structured) {
		if det, ok := structured.Details.(*dto.UpdateError); ok && det != nil {
			return det
		}
	}
	return nil
}

func missingUpdateIDIssues(objectType string, ids []uuid.UUID, found map[uuid.UUID]bool) []dto.UpdateIssue {
	issues := make([]dto.UpdateIssue, 0)
	for i, id := range ids {
		if found[id] {
			continue
		}
		idx := i
		issues = append(issues, dto.UpdateIssue{
			ObjectType: objectType,
			Index:      &idx,
			Path:       fmt.Sprintf("items[%d].id", i),
			Reason:     fmt.Sprintf("%s 记录不存在", objectType),
			Suggestion: "核对目标 ID 是否存在或已被硬删除",
		})
	}
	return issues
}

func notFoundUpdateError(objectType string, code int, issues []dto.UpdateIssue) error {
	msg := "资源不存在"
	if code == apperr.CodeMemoryNotFound {
		msg = "记忆不存在"
	}
	det := &dto.UpdateError{
		Stage: "validate", Outcome: "rolled_back", Issues: issues, Cause: gorm.ErrRecordNotFound,
	}
	return apperr.WithDetails(apperr.New(code, msg, gorm.ErrRecordNotFound), det)
}

func runUpdateTx(
	ctx context.Context,
	db *gorm.DB,
	objectType string,
	collectIDs func() []uuid.UUID,
	fn func(tx *gorm.DB) error,
) error {
	tx := db.WithContext(ctx).Begin()
	if tx.Error != nil {
		det := &dto.UpdateError{
			Stage: "begin", Outcome: "not_applied", Cause: tx.Error,
			Issues: []dto.UpdateIssue{{ObjectType: objectType, Reason: "无法开启更新事务"}},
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
		existing := updateFailureDetails(err)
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
		det := &dto.UpdateError{
			Stage: "update_" + objectType, Outcome: "rolled_back", Cause: err,
			Issues: []dto.UpdateIssue{{ObjectType: objectType, Reason: objectType + " 更新失败"}},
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
		det := &dto.UpdateError{
			Stage: "commit", Outcome: "unknown", IDs: collectIDs(), Cause: err,
			Issues: []dto.UpdateIssue{{
				ObjectType: objectType,
				Reason:     "更新事务提交结果无法确认",
				Suggestion: "先按返回的 ID 核对数据库状态，再决定是否重试",
			}},
		}
		return apperr.WithDetails(err, det)
	}
	closed = true
	return nil
}

// 合并时只替换已声明的语义字段，保留未修改字段的指针和 JSON 表示。
func patchedString(current *string, fields map[string]any, key string) *string {
	value, ok := fields[key]
	if !ok {
		return current
	}
	if value == nil {
		return nil
	}
	text := value.(string)
	return &text
}

func updatedEventText(item event.Event, fields map[string]any) string {
	if content, ok := fields["content"]; ok {
		item.Content = content.(string)
	}
	item.TimeText = patchedString(item.TimeText, fields, "time_text")
	return util.EventText(item)
}
func updatedRuleText(item rule.Rule, fields map[string]any) string {
	if content, ok := fields["content"]; ok {
		item.Content = content.(string)
	}
	item.Condition = patchedString(item.Condition, fields, "condition")
	return util.RuleText(item)
}
func updatedEntityText(item entity.Entity, fields map[string]any) string {
	item.EntityType = patchedString(item.EntityType, fields, "entity_type")
	item.Name = patchedString(item.Name, fields, "name")
	item.AttrKey = patchedString(item.AttrKey, fields, "attr_key")
	if value, ok := fields["attr_value"]; ok {
		item.AttrValue = value.(datatypes.JSON)
	}
	return util.EntityText(item)
}
func updatedKnowledgeText(item knowledge.Knowledge, fields map[string]any) string {
	if title, ok := fields["title"]; ok {
		item.Title = title.(string)
	}
	if description, ok := fields["description"]; ok {
		item.Description = description.(string)
	}
	if tags, ok := fields["tags"]; ok {
		item.Tags = tags.([]string)
	}
	return util.KnowledgeText(item)
}

func setEmbeddingUpdates(ctx context.Context, embedder util.Embedder, ids []uuid.UUID, texts []string, updates map[uuid.UUID]map[string]any) error {
	vectors, err := util.GenerateEmbeddings(ctx, embedder, texts)
	if err != nil {
		return apperr.WithDetails(err, &dto.UpdateError{Stage: "embedding", Outcome: "rolled_back", Cause: err})
	}
	for i, id := range ids {
		if updates[id] == nil {
			updates[id] = make(map[string]any)
		}
		updates[id]["embedding"] = vectors[i]
	}
	return nil
}

func wrapSubtableUpdateErr(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return apperr.New(apperr.CodeDatabaseError, "数据存储服务异常", err)
	}
	return err
}
