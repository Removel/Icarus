package service

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/utils"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/util"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/docstore"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/graphstore"
)

// Package service 编排完整记忆创建；通用辅助逻辑位于 utils。
type KnowledgeCreateService struct {
	embedder     util.Embedder
	graph        graphstore.Writer
	graphTimeout time.Duration
	db           *gorm.DB
	memory       *memory.MemoryService
	knowledge    *knowledge.KnowledgeService
	docStore     docstore.DocumentStore
}

func NewKnowledgeCreateService(db *gorm.DB, memoryService *memory.MemoryService, knowledgeService *knowledge.KnowledgeService, docStore docstore.DocumentStore,
	graph graphstore.Writer, graphTimeout time.Duration, embedder util.Embedder,
) *KnowledgeCreateService {
	return &KnowledgeCreateService{embedder: embedder, graph: graph, graphTimeout: graphTimeout, db: db, memory: memoryService, knowledge: knowledgeService, docStore: docStore}
}

func (s *KnowledgeCreateService) Available() error {
	if s == nil || s.graph == nil || s.db == nil || s.memory == nil || s.knowledge == nil || s.docStore == nil {
		return utils.WithCreateDetails(utils.UnavailableCreate("knowledge"))
	}
	return nil
}

func (s *KnowledgeCreateService) MaxFileBytes() int64 {
	if s == nil || s.graph == nil || s.docStore == nil {
		return 0
	}
	return s.docStore.MaxFileBytes()
}

// CreateKnowledge 无锁暂存上传，在文档提交锁内双写数据库并按结果补偿文档。
func (s *KnowledgeCreateService) CreateKnowledge(ctx context.Context, request dto.KnowledgeCreateRequest, filename string, file io.Reader) (*dto.KnowledgeCreateResponse, error) {
	if err := s.Available(); err != nil {
		return nil, err
	}
	metadata, detail, explicitPath, err := request.Models()
	if err != nil {
		return nil, utils.WithCreateDetails(err)
	}
	if file == nil || strings.TrimSpace(filename) == "" {
		return nil, utils.WithCreateDetails(&dto.CreateError{
			Stage: "validate", Outcome: "not_applied", Cause: gorm.ErrInvalidData,
			Issues: []dto.CreateIssue{{ObjectType: "knowledge", Path: "file", Reason: "必须提供上传文件与非空文件名", Suggestion: "选择知识文档后重新提交"}},
		})
	}
	vectors, err := util.GenerateEmbeddings(ctx, s.embedder, []string{util.KnowledgeText(*detail)})
	if err != nil {
		return nil, utils.WithCreateDetails(&dto.CreateError{Stage: "embedding", Outcome: "not_applied", Cause: err})
	}
	metadata.Embedding = &vectors[0]
	staged, err := s.docStore.Stage(ctx, filename, file)
	if err != nil {
		stage := "stage_document"
		code, _, _, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
		if code == apperr.CodeInvalidArgument || code == apperr.CodeMissingArgument || code == apperr.CodeInvalidRequestBody {
			stage = "validate"
		}
		failure := &dto.CreateError{
			Stage: stage, Outcome: "not_applied", Cause: err,
			Issues: []dto.CreateIssue{{ObjectType: "knowledge", Path: "file", Reason: "知识文档暂存失败", Suggestion: "检查上传文件与文档存储状态后重试"}},
		}
		return nil, apperr.WithDetails(err, failure)
	}
	defer staged.Cleanup()

	session, err := s.docStore.BeginCommit(ctx, staged, explicitPath)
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
			failure.Issues = []dto.CreateIssue{{ObjectType: "knowledge", Path: "document_path", Reason: "目标文档路径已存在", Suggestion: "更换 document_path 后重试，避免覆盖已有文档"}}
		}
		return nil, apperr.WithDetails(err, failure)
	}
	defer session.Close()
	saved := session.Saved()
	detail.DocumentPath = saved.DocumentPath
	detail.DocumentRevision = saved.DocumentRevision
	detail.ContentHash = saved.ContentHash

	items := []memory.Memory{*metadata}
	err = utils.WriteCreate(ctx, s.db, s.memory, "knowledge", items, false, func(tx *gorm.DB, _ int, id uuid.UUID) error {
		detail.MemoryID = id
		return s.knowledge.Create(ctx, tx, detail)
	})
	if err != nil {
		var failure *dto.CreateError
		if errors.As(err, &failure) && failure.Outcome != "unknown" {
			if rbErr := session.Rollback(context.WithoutCancel(ctx)); rbErr != nil {
				failure.Outcome = "unknown"
				failure.Cause = errors.Join(failure.Cause, rbErr)
				failure.Issues = append(failure.Issues, dto.CreateIssue{
					ObjectType: "knowledge", Path: "document_path", Reason: "知识文档补偿失败",
					Suggestion: "先核对数据库、文档文件与 Git 提交状态，勿直接重复创建",
				})
			}
		}
		return nil, utils.WithCreateDetails(err)
	}
	{
		graphCtx, graphCancel := context.WithTimeout(ctx, s.graphTimeout)
		graphErr := util.WriteMemoryNodes(graphCtx, s.db, s.graph, []uuid.UUID{items[0].ID})
		graphCancel()
		if graphErr != nil {
			return nil, apperr.GraphWriteFailure(graphErr, []uuid.UUID{items[0].ID}, nil, nil)
		}
	}
	return &dto.KnowledgeCreateResponse{Memory: memory.NewMemoryResponse(items[0]), Knowledge: knowledge.NewKnowledgeResponse(*detail)}, nil
}

// RunDomainWrite 在原单表写入周围核对落库结果，不改变事务或文档语义。
func (s *KnowledgeCreateService) RunDomainWrite(ctx context.Context, ids func() []uuid.UUID, write func() error) error {
	if s == nil || s.graph == nil {
		return gorm.ErrInvalidDB
	}
	return util.RunDomainWrite(ctx, s.db, s.graphTimeout, "knowledge", ids, write, func(graphCtx context.Context, targets []uuid.UUID) error {
		return util.WriteMemoryNodes(graphCtx, s.db, s.graph, targets)
	}, false)
}
