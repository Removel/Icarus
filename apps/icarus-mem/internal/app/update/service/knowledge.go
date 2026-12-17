package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"maps"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/update/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/util"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/docstore"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/graphstore"
)

type UploadedKnowledgeFile struct {
	Filename string
	Content  io.Reader
}

type KnowledgeUpdateService struct {
	embedder     util.Embedder
	graph        graphstore.Writer
	graphTimeout time.Duration
	db           *gorm.DB
	memory       *memory.MemoryService
	knowledge    *knowledge.KnowledgeService
	docStore     docstore.DocumentStore
}

func NewKnowledgeUpdateService(
	db *gorm.DB,
	memorySvc *memory.MemoryService,
	knowledgeSvc *knowledge.KnowledgeService,
	docStore docstore.DocumentStore,
	graph graphstore.Writer, graphTimeout time.Duration, embedder util.Embedder,
) *KnowledgeUpdateService {
	return &KnowledgeUpdateService{embedder: embedder, graph: graph, graphTimeout: graphTimeout,
		db: db, memory: memorySvc, knowledge: knowledgeSvc, docStore: docStore,
	}
}

func (s *KnowledgeUpdateService) MaxFileBytes() int64 {
	if s == nil || s.graph == nil || s.docStore == nil {
		return 0
	}
	return s.docStore.MaxFileBytes()
}

func (s *KnowledgeUpdateService) dbAvailable() error {
	if s == nil || s.graph == nil || s.db == nil || s.memory == nil || s.knowledge == nil {
		return unavailableUpdate("knowledge", "未配置更新所需的数据库或领域服务")
	}
	return nil
}

// UpdateBatch 仅更新 PG 元数据与 knowledge 登记字段（不触碰 docstore）。
func (s *KnowledgeUpdateService) UpdateBatch(ctx context.Context, plans []dto.KnowledgeUpdatePlan) ([]dto.KnowledgeUpdateResponse, error) {
	if err := s.dbAvailable(); err != nil {
		return nil, err
	}
	if len(plans) == 0 || len(plans) > 100 {
		return nil, dto.InvalidArgError("knowledge", nil, "items", "批量更新长度必须在 1 到 100 之间", "", gorm.ErrInvalidData)
	}
	ids := make([]uuid.UUID, len(plans))
	memUpdates := make(map[uuid.UUID]map[string]any)
	detailUpdates := make(map[uuid.UUID]map[string]any)
	for i, p := range plans {
		ids[i] = p.ID
		if len(p.MemoryFields) > 0 {
			memUpdates[p.ID] = maps.Clone(p.MemoryFields)
		}
		if len(p.DetailFields) > 0 {
			detailUpdates[p.ID] = p.DetailFields
		}
	}

	var result []dto.KnowledgeUpdateResponse
	err := runUpdateTx(ctx, s.db, "knowledge", func() []uuid.UUID { return ids }, func(tx *gorm.DB) error {
		locked, err := s.memory.GetBatchForUpdate(ctx, tx, ids)
		if err != nil {
			return err
		}
		byID := make(map[uuid.UUID]memory.Memory, len(locked))
		found := make(map[uuid.UUID]bool, len(locked))
		for _, m := range locked {
			byID[m.ID] = m
			found[m.ID] = true
		}
		if issues := missingUpdateIDIssues("knowledge", ids, found); len(issues) > 0 {
			return notFoundUpdateError("knowledge", apperr.CodeMemoryNotFound, issues)
		}
		var mismatch []dto.UpdateIssue
		for i, id := range ids {
			if byID[id].Kind != "knowledge" {
				idx := i
				mismatch = append(mismatch, dto.UpdateIssue{
					ObjectType: "knowledge", Index: &idx, Path: fmt.Sprintf("items[%d].id", i),
					Reason: fmt.Sprintf("目标记忆类型为 %s，与 knowledge 接口不匹配", byID[id].Kind),
				})
			}
		}
		if len(mismatch) > 0 {
			det := &dto.UpdateError{Stage: "validate", Outcome: "rolled_back", Issues: mismatch, Cause: gorm.ErrInvalidData}
			return apperr.WithDetails(apperr.New(apperr.CodeMemoryKindMismatch, "记忆类型不匹配", gorm.ErrInvalidData), det)
		}

		if len(detailUpdates) > 0 {
			rows, err := s.knowledge.GetBatch(ctx, tx, ids)
			if err != nil {
				return err
			}
			if err := s.prepareEmbeddingUpdates(ctx, rows, detailUpdates, memUpdates); err != nil {
				return err
			}
		}

		if len(memUpdates) > 0 {
			if err := s.memory.UpdateBatch(ctx, tx, memUpdates); err != nil {
				return err
			}
		}
		if len(detailUpdates) > 0 {
			if err := s.knowledge.UpdateBatch(ctx, tx, detailUpdates); err != nil {
				return wrapSubtableUpdateErr(err)
			}
		}
		mRows, err := s.memory.GetBatchForUpdate(ctx, tx, ids)
		if err != nil {
			return err
		}
		dRows, err := s.knowledge.GetBatch(ctx, tx, ids)
		if err != nil {
			return err
		}
		mMap := make(map[uuid.UUID]memory.Memory, len(mRows))
		for _, m := range mRows {
			mMap[m.ID] = m
		}
		dMap := make(map[uuid.UUID]knowledge.Knowledge, len(dRows))
		for _, d := range dRows {
			dMap[d.MemoryID] = d
		}
		result = make([]dto.KnowledgeUpdateResponse, len(plans))
		for i, id := range ids {
			d, ok := dMap[id]
			if !ok {
				return wrapSubtableUpdateErr(gorm.ErrRecordNotFound)
			}
			result[i] = dto.KnowledgeUpdateResponse{
				Memory:    memory.NewMemoryResponse(mMap[id]),
				Knowledge: knowledge.NewKnowledgeResponse(d),
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	{
		graphCtx, graphCancel := context.WithTimeout(ctx, s.graphTimeout)
		graphErr := util.WriteMemoryNodes(graphCtx, s.db, s.graph, ids)
		graphCancel()
		if graphErr != nil {
			return nil, apperr.GraphWriteFailure(graphErr, ids, nil, nil)
		}
	}
	return result, nil
}

// UpdateOne 支持纯元数据更新，或带上传文件时按 docstore 写锁 -> PG FOR UPDATE -> Git 提交替换 -> PG Commit 的协调流程。
func (s *KnowledgeUpdateService) UpdateOne(ctx context.Context, plan dto.KnowledgeUpdatePlan, uploaded *UploadedKnowledgeFile) (*dto.KnowledgeUpdateResponse, error) {
	if err := s.dbAvailable(); err != nil {
		return nil, err
	}
	if uploaded == nil {
		items, err := s.UpdateBatch(ctx, []dto.KnowledgeUpdatePlan{plan})
		if err != nil {
			return nil, err
		}
		return &items[0], nil
	}
	if s.docStore == nil {
		return nil, unavailableUpdate("knowledge", "替换知识文档需要配置文档存储服务")
	}
	if uploaded.Content == nil || strings.TrimSpace(uploaded.Filename) == "" {
		return nil, dto.InvalidArgError("knowledge", nil, "file", "必须提供非空上传文件与文件名", "上传有效的知识文档后重试", gorm.ErrInvalidData)
	}

	staged, err := s.docStore.Stage(ctx, uploaded.Filename, uploaded.Content)
	if err != nil {
		stage := "stage_document"
		code, _, _, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
		if code == apperr.CodeInvalidArgument || code == apperr.CodeMissingArgument || code == apperr.CodeInvalidRequestBody {
			stage = "validate"
		}
		det := &dto.UpdateError{
			Stage: stage, Outcome: "not_applied", Cause: err,
			Issues: []dto.UpdateIssue{{ObjectType: "knowledge", Path: "file", Reason: "知识文档暂存失败"}},
		}
		return nil, apperr.WithDetails(err, det)
	}
	defer staged.Cleanup()

	session, err := s.docStore.BeginReplaceSession(ctx)
	if err != nil {
		det := &dto.UpdateError{
			Stage: "lock_document", Outcome: "not_applied", Cause: err,
			Issues: []dto.UpdateIssue{{ObjectType: "knowledge", Reason: "获取文档仓库写锁失败"}},
		}
		return nil, apperr.WithDetails(err, det)
	}
	defer session.Close()

	tx := s.db.WithContext(ctx).Begin()
	if tx.Error != nil {
		det := &dto.UpdateError{
			Stage: "begin", Outcome: "not_applied", Cause: tx.Error,
			Issues: []dto.UpdateIssue{{ObjectType: "knowledge", Reason: "无法开启更新事务"}},
		}
		return nil, apperr.WithDetails(tx.Error, det)
	}
	closed := false
	defer func() {
		if !closed {
			_ = tx.Rollback().Error
		}
	}()

	ids := []uuid.UUID{plan.ID}
	rollbackWithDoc := func(stage, reason string, cause error) error {
		rbErr := tx.Rollback().Error
		closed = true
		if errors.Is(rbErr, sql.ErrTxDone) {
			// 未提交的事务已被 database/sql（如请求取消）自动回滚，PG 确定未生效，仍须补偿文档。
			rbErr = nil
		}
		existing := updateFailureDetails(cause)
		if rbErr != nil {
			if existing != nil {
				existing.Outcome = "unknown"
				existing.IDs = ids
				existing.Cause = errors.Join(existing.Cause, rbErr)
				return cause
			}
			det := &dto.UpdateError{
				Stage: stage, Outcome: "unknown", IDs: ids, Cause: errors.Join(cause, rbErr),
				Issues: []dto.UpdateIssue{{ObjectType: "knowledge", Reason: reason}},
			}
			return apperr.WithDetails(cause, det)
		}
		if errors.Is(cause, apperr.ErrCompensationIncomplete) {
			if existing != nil {
				existing.Outcome = "unknown"
				existing.IDs = ids
				existing.Cause = cause
				return apperr.WithDetails(apperr.New(apperr.CodeDocumentStoreError, "知识文档存储异常", cause), existing)
			}
			det := &dto.UpdateError{
				Stage: stage, Outcome: "unknown", IDs: ids, Cause: cause,
				Issues: []dto.UpdateIssue{{ObjectType: "knowledge", Path: "document_path", Reason: "知识文档补偿未完成"}},
			}
			return apperr.WithDetails(apperr.New(apperr.CodeDocumentStoreError, "知识文档存储异常", cause), det)
		}
		if docRbErr := session.Rollback(context.WithoutCancel(ctx)); docRbErr != nil {
			joined := errors.Join(cause, docRbErr)
			if existing != nil {
				existing.Outcome = "unknown"
				existing.IDs = ids
				existing.Cause = joined
				return apperr.WithDetails(apperr.New(apperr.CodeDocumentStoreError, "知识文档存储异常", joined), existing)
			}
			det := &dto.UpdateError{
				Stage: stage, Outcome: "unknown", IDs: ids, Cause: joined,
				Issues: []dto.UpdateIssue{{ObjectType: "knowledge", Path: "document_path", Reason: "知识文档回滚失败"}},
			}
			return apperr.WithDetails(apperr.New(apperr.CodeDocumentStoreError, "知识文档存储异常", joined), det)
		}
		if existing != nil {
			existing.Outcome = "rolled_back"
			return cause
		}
		det := &dto.UpdateError{
			Stage: stage, Outcome: "rolled_back", Cause: cause,
			Issues: []dto.UpdateIssue{{ObjectType: "knowledge", Reason: reason}},
		}
		return apperr.WithDetails(cause, det)
	}

	locked, err := s.memory.GetBatchForUpdate(ctx, tx, ids)
	if err != nil {
		return nil, rollbackWithDoc("validate", "锁定记忆元数据失败", err)
	}
	if len(locked) == 0 {
		return nil, rollbackWithDoc("validate", "记忆不存在", notFoundUpdateError("knowledge", apperr.CodeMemoryNotFound, []dto.UpdateIssue{
			{ObjectType: "knowledge", Path: "id", Reason: "记忆不存在"},
		}))
	}
	if locked[0].Kind != "knowledge" {
		det := &dto.UpdateError{
			Stage: "validate", Outcome: "rolled_back", Cause: gorm.ErrInvalidData,
			Issues: []dto.UpdateIssue{{ObjectType: "knowledge", Path: "id", Reason: fmt.Sprintf("目标记忆类型为 %s，与 knowledge 接口不匹配", locked[0].Kind)}},
		}
		return nil, rollbackWithDoc("validate", "记忆类型不匹配", apperr.WithDetails(apperr.New(apperr.CodeMemoryKindMismatch, "记忆类型不匹配", gorm.ErrInvalidData), det))
	}

	kRows, err := s.knowledge.GetBatch(ctx, tx, ids)
	if err != nil {
		return nil, rollbackWithDoc("validate", "读取 knowledge 副表失败", err)
	}
	if len(kRows) != 1 {
		return nil, rollbackWithDoc("validate", "knowledge 副表记录缺失", wrapSubtableUpdateErr(gorm.ErrRecordNotFound))
	}

	memUpdates := map[uuid.UUID]map[string]any{plan.ID: maps.Clone(plan.MemoryFields)}
	if err := s.prepareEmbeddingUpdates(ctx, kRows, map[uuid.UUID]map[string]any{plan.ID: plan.DetailFields}, memUpdates); err != nil {
		return nil, rollbackWithDoc("embedding", "知识向量生成失败", err)
	}
	memoryFields := memUpdates[plan.ID]
	savedDoc, err := session.Commit(ctx, kRows[0].DocumentPath, staged)
	if err != nil {
		return nil, rollbackWithDoc("write_document", "知识文档替换提交失败", apperr.New(apperr.CodeDocumentStoreError, "知识文档存储异常", err))
	}

	if len(memoryFields) > 0 {
		if err := s.memory.Update(ctx, tx, plan.ID, memoryFields); err != nil {
			return nil, rollbackWithDoc("update_memory", "更新 memory 元数据失败", err)
		}
	}
	detailFields := make(map[string]any, len(plan.DetailFields)+2)
	for k, v := range plan.DetailFields {
		detailFields[k] = v
	}
	detailFields["document_revision"] = savedDoc.DocumentRevision
	detailFields["content_hash"] = savedDoc.ContentHash
	if err := s.knowledge.Update(ctx, tx, plan.ID, detailFields); err != nil {
		return nil, rollbackWithDoc("update_knowledge", "更新 knowledge 副表失败", wrapSubtableUpdateErr(err))
	}

	mRows, err := s.memory.GetBatchForUpdate(ctx, tx, ids)
	if err != nil {
		return nil, rollbackWithDoc("read_after_update", "读回更新结果失败", err)
	}
	updatedKRows, err := s.knowledge.GetBatch(ctx, tx, ids)
	if err != nil || len(updatedKRows) != 1 {
		if err == nil {
			err = gorm.ErrRecordNotFound
		}
		return nil, rollbackWithDoc("read_after_update", "读回 knowledge 结果失败", wrapSubtableUpdateErr(err))
	}

	if err := tx.Commit().Error; err != nil {
		closed = true
		det := &dto.UpdateError{
			Stage: "commit", Outcome: "unknown", IDs: ids, Cause: err,
			Issues: []dto.UpdateIssue{{
				ObjectType: "knowledge",
				Reason:     fmt.Sprintf("事务提交结果无法确认（已保留文档提交 %s）", savedDoc.DocumentRevision),
				Suggestion: "先按返回的 ID 核对数据库与文档状态，勿直接回退或重复提交",
			}},
		}
		return nil, apperr.WithDetails(err, det)
	}
	closed = true

	{
		graphCtx, graphCancel := context.WithTimeout(ctx, s.graphTimeout)
		graphErr := util.WriteMemoryNodes(graphCtx, s.db, s.graph, ids)
		graphCancel()
		if graphErr != nil {
			return nil, apperr.GraphWriteFailure(graphErr, ids, nil, nil)
		}
	}
	return &dto.KnowledgeUpdateResponse{
		Memory:    memory.NewMemoryResponse(mRows[0]),
		Knowledge: knowledge.NewKnowledgeResponse(updatedKRows[0]),
	}, nil
}

// RunDomainWrite 在原单表写入周围核对落库结果，不改变事务或文档语义。
func (s *KnowledgeUpdateService) RunDomainWrite(ctx context.Context, ids func() []uuid.UUID, write func() error) error {
	if s == nil || s.graph == nil {
		return gorm.ErrInvalidDB
	}
	return util.RunDomainWrite(ctx, s.db, s.graphTimeout, "knowledge", ids, write, func(graphCtx context.Context, targets []uuid.UUID) error {
		return util.WriteMemoryNodes(graphCtx, s.db, s.graph, targets)
	}, false)
}

func (s *KnowledgeUpdateService) prepareEmbeddingUpdates(ctx context.Context, rows []knowledge.Knowledge, details, updates map[uuid.UUID]map[string]any) error {
	var changedIDs []uuid.UUID
	var texts []string
	for _, item := range rows {
		fields, ok := details[item.MemoryID]
		if !ok || len(fields) == 0 {
			continue
		}
		text := updatedKnowledgeText(item, fields)
		if text != util.KnowledgeText(item) {
			changedIDs = append(changedIDs, item.MemoryID)
			texts = append(texts, text)
		}
	}
	return setEmbeddingUpdates(ctx, s.embedder, changedIDs, texts, updates)
}
