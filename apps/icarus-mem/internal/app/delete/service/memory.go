package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/delete/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/util"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/entity"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/rule"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/docstore"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/graphstore"
)

type MemoryDeleteService struct {
	graph        graphstore.Writer
	graphTimeout time.Duration
	db           *gorm.DB
	memory       *memory.MemoryService
	event        *event.EventService
	rule         *rule.RuleService
	entity       *entity.EntityService
	knowledge    *knowledge.KnowledgeService
	link         *link.LinkService
	docStore     docstore.DocumentStore
}

func NewMemoryDeleteService(
	db *gorm.DB,
	memorySvc *memory.MemoryService,
	eventSvc *event.EventService,
	ruleSvc *rule.RuleService,
	entitySvc *entity.EntityService,
	knowledgeSvc *knowledge.KnowledgeService,
	linkSvc *link.LinkService,
	docStore docstore.DocumentStore,
	graph graphstore.Writer, graphTimeout time.Duration,
) *MemoryDeleteService {
	return &MemoryDeleteService{graph: graph, graphTimeout: graphTimeout,
		db: db, memory: memorySvc, event: eventSvc, rule: ruleSvc,
		entity: entitySvc, knowledge: knowledgeSvc, link: linkSvc, docStore: docStore,
	}
}

func (s *MemoryDeleteService) softAvailable() error {
	if s == nil || s.graph == nil || s.db == nil || s.memory == nil || s.link == nil {
		return unavailableDelete("memory", "未配置删除所需的数据库或领域服务")
	}
	return nil
}

func (s *MemoryDeleteService) hardAvailable() error {
	if s == nil || s.graph == nil || s.db == nil || s.memory == nil || s.event == nil ||
		s.rule == nil || s.entity == nil || s.knowledge == nil || s.link == nil {
		return unavailableDelete("memory", "未配置删除所需的数据库或领域服务")
	}
	return nil
}

// SoftDelete 软删除记忆及其所有直连非 deleted 边，对已 deleted 记录幂等成功。
func (s *MemoryDeleteService) SoftDelete(ctx context.Context, ids []uuid.UUID) (*dto.DeleteResponse, error) {
	if err := s.softAvailable(); err != nil {
		return nil, err
	}
	if err := validateBatchIDsCount("memory", ids); err != nil {
		return nil, err
	}

	var cascadedLinkIDs []uuid.UUID
	var brokenEvolution []dto.BrokenEvolutionLink
	collectIDs := func() []uuid.UUID {
		all := make([]uuid.UUID, 0, len(ids)+len(cascadedLinkIDs))
		all = append(all, ids...)
		all = append(all, cascadedLinkIDs...)
		return all
	}

	err := runDeleteTx(ctx, s.db, "memory", collectIDs, func(tx *gorm.DB) error {
		locked, err := s.memory.GetBatchForUpdate(ctx, tx, ids)
		if err != nil {
			return err
		}
		found := make(map[uuid.UUID]bool, len(locked))
		for _, m := range locked {
			found[m.ID] = true
		}
		if issues := missingIDIssues("memory", ids, found); len(issues) > 0 {
			return notFoundDeleteError("memory", apperr.CodeMemoryNotFound, "rolled_back", issues)
		}

		incident, err := s.link.FindIncidentForUpdate(ctx, tx, "memory", ids, false)
		if err != nil {
			return err
		}
		cascadedLinkIDs, brokenEvolution = extractIncidentLinks(incident)
		for _, chunk := range chunkUUIDs(cascadedLinkIDs, 100) {
			if err := s.link.DeleteBatch(ctx, tx, chunk); err != nil {
				return err
			}
		}
		return s.memory.DeleteBatch(ctx, tx, ids)
	})
	if err != nil {
		return nil, err
	}
	{
		graphCtx, graphCancel := context.WithTimeout(ctx, s.graphTimeout)
		graphErr := func() error {
			if err := util.WriteMemoryNodes(graphCtx, s.db, s.graph, ids); err != nil {
				return err
			}
			if err := util.WriteLinkEdges(graphCtx, s.db, s.graph, cascadedLinkIDs); err != nil {
				return err
			}
			return nil
		}()
		graphCancel()
		if graphErr != nil {
			return nil, apperr.GraphWriteFailure(graphErr, ids, nil, cascadedLinkIDs)
		}
	}
	return &dto.DeleteResponse{
		DeletedIDs:           copyUUIDs(ids),
		CascadedLinkIDs:      cascadedLinkIDs,
		BrokenEvolutionLinks: brokenEvolution,
	}, nil
}

// HardDelete 物理删除任意状态的记忆、副表、直连边，并在含 knowledge 时两阶段联动 docstore 执行 git rm 提交。
func (s *MemoryDeleteService) HardDelete(ctx context.Context, ids []uuid.UUID) (*dto.DeleteResponse, error) {
	if err := s.hardAvailable(); err != nil {
		return nil, err
	}
	if err := validateBatchIDsCount("memory", ids); err != nil {
		return nil, err
	}

	preRead, err := s.memory.GetBatchForUpdate(ctx, nil, ids)
	if err != nil {
		det := &dto.DeleteError{
			Stage: "validate", Outcome: "not_applied", Cause: err,
			Issues: []dto.DeleteIssue{{ObjectType: "memory", Reason: "预读记忆类型失败"}},
		}
		return nil, apperr.WithDetails(err, det)
	}
	needsDocLock := false
	for _, m := range preRead {
		if m.Kind == "knowledge" {
			needsDocLock = true
			break
		}
	}
	if needsDocLock && s.docStore == nil {
		return nil, unavailableDelete("knowledge", "硬删除 knowledge 需要配置文档存储服务")
	}

	for attempt := 0; attempt < 2; attempt++ {
		resp, needRetryWithDocLock, err := s.hardDeleteOnce(ctx, ids, needsDocLock)
		if needRetryWithDocLock && attempt == 0 {
			needsDocLock = true
			continue
		}
		if err == nil {
			{
				graphCtx, graphCancel := context.WithTimeout(ctx, s.graphTimeout)
				graphErr := func() error {
					if err := util.WriteMemoryNodes(graphCtx, s.db, s.graph, ids); err != nil {
						return err
					}
					if err := util.WriteLinkEdges(graphCtx, s.db, s.graph, resp.CascadedLinkIDs); err != nil {
						return err
					}
					return nil
				}()
				graphCancel()
				if graphErr != nil {
					return nil, apperr.GraphWriteFailure(graphErr, ids, nil, resp.CascadedLinkIDs)
				}
			}
		}
		return resp, err
	}
	return nil, unavailableDelete("memory", "删除并发重试失败")
}

var errRetryWithDocLock = errors.New("retry hard delete with docstore lock")

func (s *MemoryDeleteService) hardDeleteOnce(ctx context.Context, ids []uuid.UUID, lockDocStore bool) (*dto.DeleteResponse, bool, error) {
	var session docstore.DeleteSession
	if lockDocStore {
		if s.docStore == nil {
			return nil, false, unavailableDelete("knowledge", "硬删除 knowledge 需要配置文档存储服务")
		}
		var err error
		session, err = s.docStore.BeginDeleteSession(ctx)
		if err != nil {
			det := &dto.DeleteError{
				Stage: "lock_document", Outcome: "not_applied", Cause: err,
				Issues: []dto.DeleteIssue{{ObjectType: "knowledge", Reason: "获取文档仓库写锁失败"}},
			}
			return nil, false, apperr.WithDetails(err, det)
		}
		defer session.Close()
	}

	tx := s.db.WithContext(ctx).Begin()
	if tx.Error != nil {
		det := &dto.DeleteError{
			Stage: "begin", Outcome: "not_applied", Cause: tx.Error,
			Issues: []dto.DeleteIssue{{ObjectType: "memory", Reason: "无法开启删除事务"}},
		}
		return nil, false, apperr.WithDetails(tx.Error, det)
	}
	closed := false
	defer func() {
		if !closed {
			_ = tx.Rollback().Error
		}
	}()

	var cascadedLinkIDs []uuid.UUID
	var brokenEvolution []dto.BrokenEvolutionLink
	collectIDs := func() []uuid.UUID {
		all := make([]uuid.UUID, 0, len(ids)+len(cascadedLinkIDs))
		all = append(all, ids...)
		all = append(all, cascadedLinkIDs...)
		return all
	}

	rollbackWithDoc := func(stage, objType, reason string, cause error) error {
		rbErr := tx.Rollback().Error
		closed = true
		existing := deleteFailureDetails(cause)
		if rbErr != nil {
			if existing != nil {
				existing.Outcome = "unknown"
				existing.IDs = collectIDs()
				existing.Cause = errors.Join(existing.Cause, rbErr)
				return cause
			}
			det := &dto.DeleteError{
				Stage: stage, Outcome: "unknown", IDs: collectIDs(), Cause: errors.Join(cause, rbErr),
				Issues: []dto.DeleteIssue{{ObjectType: objType, Reason: reason, Suggestion: "回滚结果无法确认；先核对数据库状态"}},
			}
			return apperr.WithDetails(cause, det)
		}
		if errors.Is(cause, apperr.ErrCompensationIncomplete) {
			if existing != nil {
				existing.Outcome = "unknown"
				existing.IDs = collectIDs()
				existing.Cause = cause
				return apperr.WithDetails(apperr.New(apperr.CodeDocumentStoreError, "知识文档存储异常", cause), existing)
			}
			det := &dto.DeleteError{
				Stage: stage, Outcome: "unknown", IDs: collectIDs(), Cause: cause,
				Issues: []dto.DeleteIssue{{
					ObjectType: "knowledge", Path: "document_path", Reason: "知识文档删除补偿未完成",
					Suggestion: "先核对数据库与 Git 提交状态，勿盲目重复执行",
				}},
			}
			return apperr.WithDetails(apperr.New(apperr.CodeDocumentStoreError, "知识文档存储异常", cause), det)
		}
		if session != nil {
			if docRbErr := session.Rollback(context.WithoutCancel(ctx)); docRbErr != nil {
				joined := errors.Join(cause, docRbErr)
				if existing != nil {
					existing.Outcome = "unknown"
					existing.IDs = collectIDs()
					existing.Cause = joined
					existing.Issues = append(existing.Issues, dto.DeleteIssue{
						ObjectType: "knowledge", Path: "document_path", Reason: "知识文档补偿回滚失败",
						Suggestion: "先核对数据库与 Git 提交状态",
					})
					return apperr.WithDetails(apperr.New(apperr.CodeDocumentStoreError, "知识文档存储异常", joined), existing)
				}
				det := &dto.DeleteError{
					Stage: stage, Outcome: "unknown", IDs: collectIDs(), Cause: joined,
					Issues: []dto.DeleteIssue{{
						ObjectType: "knowledge", Path: "document_path", Reason: "知识文档补偿回滚失败",
						Suggestion: "先核对数据库与 Git 提交状态",
					}},
				}
				return apperr.WithDetails(apperr.New(apperr.CodeDocumentStoreError, "知识文档存储异常", joined), det)
			}
		}
		if existing != nil {
			existing.Outcome = "rolled_back"
			return cause
		}
		det := &dto.DeleteError{
			Stage: stage, Outcome: "rolled_back", Cause: cause,
			Issues: []dto.DeleteIssue{{ObjectType: objType, Reason: reason}},
		}
		return apperr.WithDetails(cause, det)
	}

	locked, err := s.memory.GetBatchForUpdate(ctx, tx, ids)
	if err != nil {
		return nil, false, rollbackWithDoc("validate", "memory", "锁定记忆元数据失败", err)
	}
	found := make(map[uuid.UUID]bool, len(locked))
	var eventIDs, ruleIDs, entityIDs, knowledgeIDs []uuid.UUID
	for _, m := range locked {
		found[m.ID] = true
		switch m.Kind {
		case "event":
			eventIDs = append(eventIDs, m.ID)
		case "rule":
			ruleIDs = append(ruleIDs, m.ID)
		case "entity":
			entityIDs = append(entityIDs, m.ID)
		case "knowledge":
			knowledgeIDs = append(knowledgeIDs, m.ID)
		}
	}
	if issues := missingIDIssues("memory", ids, found); len(issues) > 0 {
		return nil, false, rollbackWithDoc("validate", "memory", "记忆不存在", notFoundDeleteError("memory", apperr.CodeMemoryNotFound, "rolled_back", issues))
	}
	if len(knowledgeIDs) > 0 && session == nil {
		_ = tx.Rollback().Error
		closed = true
		if s.docStore == nil {
			return nil, false, unavailableDelete("knowledge", "硬删除 knowledge 需要配置文档存储服务")
		}
		return nil, true, errRetryWithDocLock
	}

	incident, err := s.link.FindIncidentForUpdate(ctx, tx, "memory", ids, true)
	if err != nil {
		return nil, false, rollbackWithDoc("delete_link", "link", "查询直连关系失败", err)
	}
	cascadedLinkIDs, brokenEvolution = extractIncidentLinks(incident)
	for _, chunk := range chunkUUIDs(cascadedLinkIDs, 100) {
		if err := s.link.HardDeleteBatch(ctx, tx, chunk); err != nil {
			return nil, false, rollbackWithDoc("delete_link", "link", "物理删除直连关系失败", err)
		}
	}

	var docPaths []string
	if len(knowledgeIDs) > 0 {
		kRows, err := s.knowledge.GetBatch(ctx, tx, knowledgeIDs)
		if err != nil {
			return nil, false, rollbackWithDoc("delete_knowledge", "knowledge", "查询 knowledge 副表失败", err)
		}
		if len(kRows) != len(knowledgeIDs) {
			inconsistent := apperr.New(apperr.CodeDatabaseError, "数据存储服务异常", fmt.Errorf("missing knowledge detail rows: got %d want %d", len(kRows), len(knowledgeIDs)))
			return nil, false, rollbackWithDoc("delete_knowledge", "knowledge", "knowledge 副表记录缺失", inconsistent)
		}
		docPaths = make([]string, 0, len(kRows))
		for _, k := range kRows {
			docPaths = append(docPaths, k.DocumentPath)
		}
		if err := s.knowledge.DeleteBatch(ctx, tx, knowledgeIDs); err != nil {
			return nil, false, rollbackWithDoc("delete_knowledge", "knowledge", "物理删除 knowledge 副表失败", wrapSubtableDeleteErr(err))
		}
	}
	if len(eventIDs) > 0 {
		if err := s.event.DeleteBatch(ctx, tx, eventIDs); err != nil {
			return nil, false, rollbackWithDoc("delete_event", "event", "物理删除 event 副表失败", wrapSubtableDeleteErr(err))
		}
	}
	if len(ruleIDs) > 0 {
		if err := s.rule.DeleteBatch(ctx, tx, ruleIDs); err != nil {
			return nil, false, rollbackWithDoc("delete_rule", "rule", "物理删除 rule 副表失败", wrapSubtableDeleteErr(err))
		}
	}
	if len(entityIDs) > 0 {
		if err := s.entity.DeleteBatch(ctx, tx, entityIDs); err != nil {
			return nil, false, rollbackWithDoc("delete_entity", "entity", "物理删除 entity 副表失败", wrapSubtableDeleteErr(err))
		}
	}
	if err := s.memory.HardDeleteBatch(ctx, tx, ids); err != nil {
		return nil, false, rollbackWithDoc("delete_memory", "memory", "物理删除 memory 主表失败", err)
	}

	var docRevision string
	if len(docPaths) > 0 && session != nil {
		if err := session.Commit(ctx, docPaths); err != nil {
			docErr := apperr.New(apperr.CodeDocumentStoreError, "知识文档存储异常", err)
			return nil, false, rollbackWithDoc("delete_document", "knowledge", "知识文档 Git 删除提交失败", docErr)
		}
		docRevision = session.Revision()
	}

	if err := tx.Commit().Error; err != nil {
		closed = true
		reason := "删除事务提交结果无法确认"
		if docRevision != "" {
			reason = fmt.Sprintf("事务提交结果无法确认（已保留文档提交 %s）", docRevision)
		}
		det := &dto.DeleteError{
			Stage: "commit", Outcome: "unknown", IDs: collectIDs(), Cause: err,
			Issues: []dto.DeleteIssue{{
				ObjectType: "memory",
				Reason:     reason,
				Suggestion: "先按返回的 ID 核对数据库与文档状态，勿盲目重复执行",
			}},
		}
		return nil, false, apperr.WithDetails(err, det)
	}
	closed = true

	return &dto.DeleteResponse{
		DeletedIDs:           copyUUIDs(ids),
		CascadedLinkIDs:      cascadedLinkIDs,
		BrokenEvolutionLinks: brokenEvolution,
		DocumentRevision:     docRevision,
	}, false, nil
}

func wrapSubtableDeleteErr(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return apperr.New(apperr.CodeDatabaseError, "数据存储服务异常", err)
	}
	return err
}

// RunDomainMemoryWrite 在原单表写入周围核对落库结果，不改变事务或文档语义。
func (s *MemoryDeleteService) RunDomainMemoryWrite(ctx context.Context, ids func() []uuid.UUID, write func() error) error {
	if s == nil || s.graph == nil {
		return gorm.ErrInvalidDB
	}
	return util.RunDomainWrite(ctx, s.db, s.graphTimeout, "memory", ids, write, func(graphCtx context.Context, targets []uuid.UUID) error {
		return util.WriteMemoryNodes(graphCtx, s.db, s.graph, targets)
	}, true)
}

// RunDomainEventWrite 在原单表写入周围核对落库结果，不改变事务或文档语义。
func (s *MemoryDeleteService) RunDomainEventWrite(ctx context.Context, ids func() []uuid.UUID, write func() error) error {
	if s == nil || s.graph == nil {
		return gorm.ErrInvalidDB
	}
	return util.RunDomainWrite(ctx, s.db, s.graphTimeout, "event", ids, write, func(graphCtx context.Context, targets []uuid.UUID) error {
		return util.WriteMemoryNodes(graphCtx, s.db, s.graph, targets)
	}, true)
}

// RunDomainRuleWrite 在原单表写入周围核对落库结果，不改变事务或文档语义。
func (s *MemoryDeleteService) RunDomainRuleWrite(ctx context.Context, ids func() []uuid.UUID, write func() error) error {
	if s == nil || s.graph == nil {
		return gorm.ErrInvalidDB
	}
	return util.RunDomainWrite(ctx, s.db, s.graphTimeout, "rule", ids, write, func(graphCtx context.Context, targets []uuid.UUID) error {
		return util.WriteMemoryNodes(graphCtx, s.db, s.graph, targets)
	}, true)
}

// RunDomainEntityWrite 在原单表写入周围核对落库结果，不改变事务或文档语义。
func (s *MemoryDeleteService) RunDomainEntityWrite(ctx context.Context, ids func() []uuid.UUID, write func() error) error {
	if s == nil || s.graph == nil {
		return gorm.ErrInvalidDB
	}
	return util.RunDomainWrite(ctx, s.db, s.graphTimeout, "entity", ids, write, func(graphCtx context.Context, targets []uuid.UUID) error {
		return util.WriteMemoryNodes(graphCtx, s.db, s.graph, targets)
	}, true)
}

// RunDomainKnowledgeWrite 在原单表写入周围核对落库结果，不改变事务或文档语义。
func (s *MemoryDeleteService) RunDomainKnowledgeWrite(ctx context.Context, ids func() []uuid.UUID, write func() error) error {
	if s == nil || s.graph == nil {
		return gorm.ErrInvalidDB
	}
	return util.RunDomainWrite(ctx, s.db, s.graphTimeout, "knowledge", ids, write, func(graphCtx context.Context, targets []uuid.UUID) error {
		return util.WriteMemoryNodes(graphCtx, s.db, s.graph, targets)
	}, true)
}
