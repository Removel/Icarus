package service

import (
	"fmt"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
)

// indexCreateIssues 为校验错误添加输入位置，不改写 DTO 的原始校验结果。
func indexCreateIssues(issues []dto.CreateIssue, index int) []dto.CreateIssue {
	indexed := make([]dto.CreateIssue, 0, len(issues))
	for _, issue := range issues {
		issue.Index = &index
		issue.Path = fmt.Sprintf("items[%d].%s", index, issue.Path)
		indexed = append(indexed, issue)
	}
	return indexed
}
