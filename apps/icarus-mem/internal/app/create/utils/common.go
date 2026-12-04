package utils

import (
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
)

// IndexCreateIssues 为校验错误添加输入位置，不改写 DTO 的原始校验结果。
func IndexCreateIssues(issues []dto.CreateIssue, index int) []dto.CreateIssue {
	indexed := make([]dto.CreateIssue, 0, len(issues))
	for _, issue := range issues {
		issue.Index = &index
		issue.Path = fmt.Sprintf("items[%d].%s", index, issue.Path)
		indexed = append(indexed, issue)
	}
	return indexed
}

// WithCreateDetails 为统一错误中间件保留创建详情，不改变已有业务码或错误链。
func WithCreateDetails(err error) error {
	if failure, ok := err.(*dto.CreateError); ok {
		return apperr.WithDetails(err, failure)
	}
	return err
}

func ChunkUUIDs(ids []uuid.UUID, size int) [][]uuid.UUID {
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

func LinkKeyOf(item link.Link) link.LinkKey {
	return link.LinkKey{
		FromKind: item.FromKind,
		FromRef:  item.FromRef,
		ToKind:   item.ToKind,
		ToRef:    item.ToRef,
		Category: item.Category,
	}
}

func LinkConflictError(issues []dto.CreateIssue) error {
	return apperr.WithDetails(
		apperr.New(apperr.CodeResourceConflict, "关系已存在", gorm.ErrDuplicatedKey),
		&dto.CreateError{
			Stage:   "validate",
			Outcome: "not_applied",
			Issues:  issues,
			Cause:   gorm.ErrDuplicatedKey,
		},
	)
}
