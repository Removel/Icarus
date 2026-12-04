package service

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/utils"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/rule"
)

type RuleCreateService struct {
	db     *gorm.DB
	memory *memory.MemoryService
	rule   *rule.RuleService
}

func NewRuleCreateService(db *gorm.DB, memoryService *memory.MemoryService, ruleService *rule.RuleService) *RuleCreateService {
	return &RuleCreateService{db: db, memory: memoryService, rule: ruleService}
}

func (s *RuleCreateService) CreateRule(ctx context.Context, request dto.RuleCreateRequest) (*dto.RuleCreateResponse, error) {
	metadata, detail, err := request.Models()
	if err != nil {
		return nil, err
	}
	results, err := s.write(ctx, []memory.Memory{*metadata}, []rule.Rule{*detail}, false)
	if err != nil {
		return nil, err
	}
	return &results[0], nil
}

// CreateRuleBatch 整批预检查、单事务双写，任一失败不返回部分成功。
func (s *RuleCreateService) CreateRuleBatch(ctx context.Context, requests []dto.RuleCreateRequest) ([]dto.RuleCreateResponse, error) {
	if len(requests) == 0 || len(requests) > 100 {
		return nil, &dto.CreateError{
			Stage: "validate", Outcome: "not_applied", Cause: gorm.ErrInvalidData,
			Issues: []dto.CreateIssue{{ObjectType: "rule", Path: "items", Reason: "一次必须提供 1 到 100 条规则", Suggestion: "调整批量条目数后重新提交"}},
		}
	}
	metadata := make([]memory.Memory, 0, len(requests))
	details := make([]rule.Rule, 0, len(requests))
	issues := make([]dto.CreateIssue, 0)
	for i, request := range requests {
		item, detail, err := request.Models()
		if err != nil {
			var failure *dto.CreateError
			if !errors.As(err, &failure) {
				return nil, err
			}
			issues = append(issues, utils.IndexCreateIssues(failure.Issues, i)...)
			continue
		}
		metadata = append(metadata, *item)
		details = append(details, *detail)
	}
	if len(issues) > 0 {
		return nil, &dto.CreateError{Stage: "validate", Outcome: "not_applied", Issues: issues, Cause: gorm.ErrInvalidData}
	}
	return s.write(ctx, metadata, details, true)
}

func (s *RuleCreateService) write(ctx context.Context, metadata []memory.Memory, details []rule.Rule, batch bool) ([]dto.RuleCreateResponse, error) {
	if s == nil || s.rule == nil {
		return nil, utils.UnavailableCreate("rule")
	}
	err := utils.WriteCreate(ctx, s.db, s.memory, "rule", metadata, batch, func(tx *gorm.DB, i int, id uuid.UUID) error {
		details[i].MemoryID = id
		return s.rule.Create(ctx, tx, &details[i])
	})
	if err != nil {
		return nil, err
	}
	results := make([]dto.RuleCreateResponse, len(metadata))
	for i := range metadata {
		results[i] = dto.RuleCreateResponse{Memory: memory.NewMemoryResponse(metadata[i]), Rule: rule.NewRuleResponse(details[i])}
	}
	return results, nil
}
