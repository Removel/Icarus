package service

import (
	"context"
	"errors"
	"fmt"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/util"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/utils"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/docstore"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/graphstore"
)

type UploadedKnowledgeFile struct {
	FieldName string
	Filename  string
	Content   io.Reader
}

type RecordKnowledgeService struct {
	embedder     util.Embedder
	graph        graphstore.Writer
	graphTimeout time.Duration
	db           *gorm.DB
	memory       *memory.MemoryService
	channel      *channel.ChannelService
	knowledge    *knowledge.KnowledgeService
	link         *link.LinkService
	docStore     docstore.DocumentStore
}

func NewRecordKnowledgeService(
	db *gorm.DB,
	memorySvc *memory.MemoryService,
	channelSvc *channel.ChannelService,
	knowledgeSvc *knowledge.KnowledgeService,
	linkSvc *link.LinkService,
	docStore docstore.DocumentStore,
	graph graphstore.Writer, graphTimeout time.Duration, embedder util.Embedder,
) *RecordKnowledgeService {
	return &RecordKnowledgeService{embedder: embedder, graph: graph, graphTimeout: graphTimeout,
		db: db, memory: memorySvc, channel: channelSvc,
		knowledge: knowledgeSvc, link: linkSvc, docStore: docStore,
	}
}

func (s *RecordKnowledgeService) Available() error {
	if s == nil || s.graph == nil || s.db == nil || s.memory == nil || s.channel == nil ||
		s.knowledge == nil || s.link == nil || s.docStore == nil {
		return utils.WithCreateDetails(utils.UnavailableCreate("knowledge"))
	}
	return nil
}

func (s *RecordKnowledgeService) MaxFileBytes() int64 {
	if s == nil || s.graph == nil || s.docStore == nil {
		return 0
	}
	return s.docStore.MaxFileBytes()
}

// CreateKnowledgeRecords 流式暂存多篇文件、单次提交 Git，并在单一 PG 事务内写入知识及联系，失败时整批补偿。
func (s *RecordKnowledgeService) CreateKnowledgeRecords(
	ctx context.Context,
	req dto.RecordKnowledgeRequest,
	files map[string]UploadedKnowledgeFile,
) (*dto.RecordKnowledgeResponse, error) {
	if err := s.Available(); err != nil {
		return nil, err
	}
	prepared, err := req.Prepare(utils.ResolveRecordDecayDays)
	if err != nil {
		return nil, utils.WithCreateDetails(err)
	}

	declared := make(map[string]int, len(prepared.Items))
	missingIssues := make([]dto.CreateIssue, 0)
	for i, item := range prepared.Items {
		declared[item.FileField] = i
		uf, ok := files[item.FileField]
		if !ok || uf.Content == nil || strings.TrimSpace(uf.Filename) == "" {
			idx := i
			missingIssues = append(missingIssues, dto.CreateIssue{
				ObjectType: "knowledge",
				Index:      &idx,
				Path:       item.FileField,
				Reason:     "缺少与 file_field 对应的有效上传文件或文件名",
				Suggestion: "按 metadata.items[].file_field 上传非空文件与文件名",
			})
		}
	}
	if len(missingIssues) > 0 {
		failure := &dto.CreateError{
			Stage: "validate", Outcome: "not_applied", Issues: missingIssues, Cause: gorm.ErrInvalidData,
		}
		return nil, apperr.WithDetails(apperr.New(apperr.CodeMissingArgument, "缺少必要文件参数", gorm.ErrInvalidData), failure)
	}

	extraIssues := make([]dto.CreateIssue, 0)
	for fieldName := range files {
		if _, ok := declared[fieldName]; !ok {
			extraIssues = append(extraIssues, dto.CreateIssue{
				ObjectType: "knowledge",
				Path:       fieldName,
				Reason:     "存在未在 metadata.items 中声明的多余文件字段",
				Suggestion: "移除多余文件字段或在 metadata.items 中补充对应条目",
			})
		}
	}
	if len(extraIssues) > 0 {
		failure := &dto.CreateError{
			Stage: "validate", Outcome: "not_applied", Issues: extraIssues, Cause: gorm.ErrInvalidData,
		}
		return nil, apperr.WithDetails(apperr.New(apperr.CodeInvalidRequestBody, "存在未声明的表单字段", gorm.ErrInvalidData), failure)
	}

	texts := make([]string, len(prepared.Items))
	for i, item := range prepared.Items {
		texts[i] = util.KnowledgeText(item.Detail)
	}
	vectors, err := util.GenerateEmbeddings(ctx, s.embedder, texts)
	if err != nil {
		return nil, utils.WithCreateDetails(&dto.CreateError{Stage: "embedding", Outcome: "not_applied", Cause: err})
	}
	for i := range prepared.Items {
		prepared.Items[i].Memory.Embedding = &vectors[i]
	}
	commitItems := make([]docstore.BatchCommitItem, len(prepared.Items))
	for i, item := range prepared.Items {
		uf := files[item.FileField]
		staged, stageErr := s.docStore.Stage(ctx, uf.Filename, uf.Content)
		if stageErr != nil {
			stage := "stage_document"
			code, _, _, _ := apperr.Resolve(stageErr, apperr.CodeResourceNotFound)
			if code == apperr.CodeInvalidArgument || code == apperr.CodeMissingArgument || code == apperr.CodeInvalidRequestBody {
				stage = "validate"
			}
			idx := i
			failure := &dto.CreateError{
				Stage: stage, Outcome: "not_applied", Cause: stageErr,
				Issues: []dto.CreateIssue{{
					ObjectType: "knowledge", Index: &idx, Path: item.FileField,
					Reason: "知识文档暂存失败", Suggestion: "检查上传文件与文档存储状态后重试",
				}},
			}
			return nil, apperr.WithDetails(stageErr, failure)
		}
		defer staged.Cleanup()
		commitItems[i] = docstore.BatchCommitItem{Staged: staged, ExplicitPath: item.ExplicitPath}
	}

	session, err := s.docStore.BeginCommitBatch(ctx, commitItems)
	if err != nil {
		failure := &dto.CreateError{
			Stage: "write_document", Outcome: "rolled_back", Cause: err,
			Issues: []dto.CreateIssue{{ObjectType: "knowledge", Reason: "知识文档保存或提交失败"}},
		}
		if errors.Is(err, apperr.ErrCompensationIncomplete) {
			failure.Outcome = "unknown"
			failure.Issues[0].Suggestion = "先核对数据库、文档文件与 Git 提交状态，勿直接重复创建"
		} else if errors.Is(err, apperr.ErrDocumentConflict) {
			failure.Outcome = "not_applied"
			failure.Issues = []dto.CreateIssue{{
				ObjectType: "knowledge", Path: "document_path",
				Reason: "目标文档路径已存在", Suggestion: "更换 document_path 后重试，避免覆盖已有文档",
			}}
		}
		return nil, apperr.WithDetails(err, failure)
	}
	defer session.Close()

	savedDocs := session.Saved()
	for i := range prepared.Items {
		prepared.Items[i].Detail.DocumentPath = savedDocs[i].DocumentPath
		prepared.Items[i].Detail.DocumentRevision = savedDocs[i].DocumentRevision
		prepared.Items[i].Detail.ContentHash = savedDocs[i].ContentHash
	}

	tx := s.db.WithContext(ctx).Begin()
	if tx.Error != nil {
		rbDocErr := session.Rollback(context.WithoutCancel(ctx))
		outcome := "rolled_back"
		cause := tx.Error
		if rbDocErr != nil {
			outcome = "unknown"
			cause = errors.Join(cause, rbDocErr)
		}
		failure := &dto.CreateError{
			Stage: "begin", Outcome: outcome, Cause: cause,
			Issues: []dto.CreateIssue{{ObjectType: "knowledge", Reason: "无法开启创建事务"}},
		}
		return nil, apperr.WithDetails(failure, failure)
	}
	closed := false
	defer func() {
		if !closed {
			_ = tx.Rollback().Error
		}
	}()

	memories := make([]memory.Memory, len(prepared.Items))
	for i, item := range prepared.Items {
		memories[i] = item.Memory
	}
	var allLinks []link.Link
	collectIDs := func() []uuid.UUID {
		ids := make([]uuid.UUID, 0, len(memories)+len(allLinks))
		for _, m := range memories {
			if m.ID != uuid.Nil {
				ids = append(ids, m.ID)
			}
		}
		for _, l := range allLinks {
			if l.ID != uuid.Nil {
				ids = append(ids, l.ID)
			}
		}
		return ids
	}

	rollbackBoth := func(stage, objType, reason string, cause error) error {
		var existing *dto.CreateError
		var structured *apperr.Error
		hasDetails := false
		if errors.As(cause, &existing) {
			hasDetails = true
		} else if errors.As(cause, &structured) {
			if det, ok := structured.Details.(*dto.CreateError); ok && det != nil {
				existing = det
				hasDetails = true
			}
		}

		rbErr := tx.Rollback().Error
		closed = true
		if rbErr != nil {
			if hasDetails {
				existing.Outcome = "unknown"
				existing.IDs = collectIDs()
				existing.Cause = errors.Join(existing.Cause, rbErr)
				return utils.WithCreateDetails(cause)
			}
			failure := &dto.CreateError{
				Stage: stage, Outcome: "unknown", IDs: collectIDs(), Cause: errors.Join(cause, rbErr),
				Issues: []dto.CreateIssue{{
					ObjectType: objType, Reason: reason,
					Suggestion: "回滚结果无法确认；保留文件并按返回的 ID 核对数据库，勿直接重复创建",
				}},
			}
			return apperr.WithDetails(failure, failure)
		}

		// PG 确定未提交，执行文档补偿。
		docRbErr := session.Rollback(context.WithoutCancel(ctx))
		if hasDetails {
			if docRbErr != nil {
				existing.Outcome = "unknown"
				existing.IDs = collectIDs()
				existing.Cause = errors.Join(existing.Cause, docRbErr)
				existing.Issues = append(existing.Issues, dto.CreateIssue{
					ObjectType: "knowledge", Path: "document_path", Reason: "知识文档补偿失败",
					Suggestion: "先核对数据库、文档文件与 Git 提交状态，勿直接重复创建",
				})
				return apperr.WithDetails(apperr.New(apperr.CodeDocumentStoreError, "知识文档存储异常", existing.Cause), existing)
			}
			existing.Outcome = "rolled_back"
			return utils.WithCreateDetails(cause)
		}

		failure := &dto.CreateError{
			Stage: stage, Outcome: "rolled_back", Cause: cause,
			Issues: []dto.CreateIssue{{ObjectType: objType, Reason: reason, Suggestion: "检查参数或存储状态后重试"}},
		}
		if docRbErr != nil {
			failure.Outcome = "unknown"
			failure.IDs = collectIDs()
			failure.Cause = errors.Join(cause, docRbErr)
			failure.Issues = append(failure.Issues, dto.CreateIssue{
				ObjectType: "knowledge", Path: "document_path", Reason: "知识文档补偿失败",
				Suggestion: "先核对数据库、文档文件与 Git 提交状态，勿直接重复创建",
			})
			return apperr.WithDetails(apperr.New(apperr.CodeDocumentStoreError, "知识文档存储异常", failure.Cause), failure)
		}
		return apperr.WithDetails(failure, failure)
	}

	if err := utils.ValidateRecordEndpointsInTx(
		ctx, tx, s.memory, s.channel, nil, s.link,
		prepared.ChannelID, "knowledge", prepared.Links, "metadata.links",
	); err != nil {
		return nil, rollbackBoth("validate", "knowledge", "端点校验失败", err)
	}

	if err := s.memory.CreateBatch(ctx, tx, memories); err != nil {
		return nil, rollbackBoth("write_memory", "knowledge", "记忆元数据写入失败", err)
	}
	refIDs := make(map[string]uuid.UUID, len(prepared.Items))
	knowledges := make([]knowledge.Knowledge, len(prepared.Items))
	for i, item := range prepared.Items {
		refIDs[item.Ref] = memories[i].ID
		k := item.Detail
		k.MemoryID = memories[i].ID
		knowledges[i] = k
	}
	if err := s.knowledge.CreateBatch(ctx, tx, knowledges); err != nil {
		return nil, rollbackBoth("write_knowledge", "knowledge", "knowledge 副表写入失败", err)
	}

	explicitLinks := utils.ResolveRecordLinks(prepared.Links, refIDs, prepared.SourceRef)
	memberships := utils.BuildMembershipLinks(memories, prepared.ChannelID, prepared.SourceRef)
	allLinks = make([]link.Link, 0, len(explicitLinks)+len(memberships))
	allLinks = append(allLinks, explicitLinks...)
	allLinks = append(allLinks, memberships...)
	if err := utils.CreateLinksInChunks(ctx, tx, s.link, allLinks); err != nil {
		return nil, rollbackBoth("write_link", "link", "link 写入失败", err)
	}

	if err := tx.Commit().Error; err != nil {
		closed = true
		failure := &dto.CreateError{
			Stage: "commit", Outcome: "unknown", IDs: collectIDs(), Cause: err,
			Issues: []dto.CreateIssue{{
				ObjectType: "knowledge",
				Reason:     fmt.Sprintf("事务提交结果无法确认（已保留文档提交 %s）", savedDocs[0].DocumentRevision),
				Suggestion: "先按返回的 ID 核对数据库与文档状态，勿直接重复创建或删除文件",
			}},
		}
		return nil, apperr.WithDetails(failure, failure)
	}
	closed = true

	memoryIDs := make([]uuid.UUID, len(memories))
	for i, m := range memories {
		memoryIDs[i] = m.ID
	}
	linkIDs := make([]uuid.UUID, len(allLinks))
	for i, l := range allLinks {
		linkIDs[i] = l.ID
	}
	{
		graphCtx, graphCancel := context.WithTimeout(ctx, s.graphTimeout)
		graphErr := func() error {
			if err := util.WriteMemoryNodes(graphCtx, s.db, s.graph, memoryIDs); err != nil {
				return err
			}
			if err := util.WriteLinkEdges(graphCtx, s.db, s.graph, linkIDs); err != nil {
				return err
			}
			return nil
		}()
		graphCancel()
		if graphErr != nil {
			return nil, apperr.GraphWriteFailure(graphErr, memoryIDs, nil, linkIDs)
		}
	}
	resp := &dto.RecordKnowledgeResponse{
		Items:       make([]dto.RecordKnowledgeItemResponse, len(prepared.Items)),
		Links:       make([]dto.RecordLinkResultResponse, len(explicitLinks)),
		Memberships: make([]dto.RecordMembershipResponse, len(memberships)),
	}
	for i, item := range prepared.Items {
		resp.Items[i] = dto.RecordKnowledgeItemResponse{
			Ref:      item.Ref,
			MemoryID: memories[i].ID,
			Knowledge: dto.RecordKnowledgeSummary{
				Title:            knowledges[i].Title,
				DocumentPath:     knowledges[i].DocumentPath,
				DocumentRevision: knowledges[i].DocumentRevision,
				ContentHash:      knowledges[i].ContentHash,
			},
		}
	}
	for i := range explicitLinks {
		resp.Links[i] = dto.RecordLinkResultResponse{Index: i, ID: allLinks[i].ID}
	}
	for i, item := range prepared.Items {
		resp.Memberships[i] = dto.RecordMembershipResponse{Ref: item.Ref, ID: allLinks[len(explicitLinks)+i].ID}
	}
	return resp, nil
}
