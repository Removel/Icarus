package service

import (
	"context"
	"crypto/sha256"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/read/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/entity"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/rule"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/docstore"
)

type ReadService struct {
	db        *gorm.DB
	memory    *memory.MemoryService
	event     *event.EventService
	rule      *rule.RuleService
	entity    *entity.EntityService
	knowledge *knowledge.KnowledgeService
	link      *link.LinkService
	docStore  docstore.DocumentStore
}

func NewReadService(
	db *gorm.DB,
	memorySvc *memory.MemoryService,
	eventSvc *event.EventService,
	ruleSvc *rule.RuleService,
	entitySvc *entity.EntityService,
	knowledgeSvc *knowledge.KnowledgeService,
	linkSvc *link.LinkService,
	docStore docstore.DocumentStore,
) *ReadService {
	return &ReadService{
		db: db, memory: memorySvc, event: eventSvc, rule: ruleSvc,
		entity: entitySvc, knowledge: knowledgeSvc, link: linkSvc, docStore: docStore,
	}
}

func (s *ReadService) dbAvailable(objectType string) error {
	if s == nil || s.db == nil || s.memory == nil || s.event == nil ||
		s.rule == nil || s.entity == nil || s.knowledge == nil || s.link == nil {
		return unavailableRead(objectType, "未配置查询所需的数据库或领域服务")
	}
	return nil
}

// BatchGet 按请求顺序聚合返回 memory 主表与副表详情（及可选活跃关系）。
func (s *ReadService) BatchGet(ctx context.Context, req dto.BatchGetRequest) (*dto.BatchGetResponse, error) {
	if err := s.dbAvailable("memory"); err != nil {
		return nil, err
	}
	statuses := []string{"active"}
	if req.IncludeArchived {
		statuses = []string{"active", "archived"}
	}
	byID, err := fetchMemoriesByStatuses(ctx, s.memory, req.IDs, statuses)
	if err != nil {
		return nil, err
	}
	if len(byID) != len(req.IDs) {
		return nil, missingIDsReadError(req.IDs, byID, "ids")
	}

	memories := make([]memory.Memory, len(req.IDs))
	for i, id := range req.IDs {
		memories[i] = byID[id]
	}
	details, err := hydrateDetails(ctx, memories, s.event, s.rule, s.entity, s.knowledge)
	if err != nil {
		return nil, err
	}

	linksByMem := make(map[uuid.UUID][]link.LinkResponse)
	if req.IncludeLinks {
		incident, err := s.link.FindActiveIncident(ctx, nil, "memory", req.IDs, nil, "both")
		if err != nil {
			return nil, err
		}
		for _, item := range incident {
			resp := link.NewLinkResponse(item)
			if item.FromKind == "memory" {
				linksByMem[item.FromRef] = append(linksByMem[item.FromRef], resp)
			}
			if item.ToKind == "memory" && (item.FromKind != "memory" || item.ToRef != item.FromRef) {
				linksByMem[item.ToRef] = append(linksByMem[item.ToRef], resp)
			}
		}
	}

	items := make([]dto.AggregatedMemoryItem, len(memories))
	for i, m := range memories {
		item := dto.AggregatedMemoryItem{
			Memory: memory.NewMemoryResponse(m),
			Detail: details[m.ID].Detail,
		}
		if req.IncludeLinks {
			ls := linksByMem[m.ID]
			if ls == nil {
				ls = []link.LinkResponse{}
			}
			item.Links = &ls
		}
		items[i] = item
	}
	return &dto.BatchGetResponse{Items: items}, nil
}

// GetKnowledgeContent 通过 docstore 安全读取 knowledge 正文文本，不暴露本地绝对路径。
func (s *ReadService) GetKnowledgeContent(ctx context.Context, id uuid.UUID, includeArchived bool) (*dto.KnowledgeContentResponse, error) {
	if err := s.dbAvailable("knowledge"); err != nil {
		return nil, err
	}
	if s.docStore == nil {
		return nil, unavailableRead("knowledge", "读取知识正文需要配置文档存储服务")
	}
	statuses := []string{"active"}
	if includeArchived {
		statuses = []string{"active", "archived"}
	}
	rows, err := s.memory.GetBatchByStatuses(ctx, nil, []uuid.UUID{id}, statuses)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, memoryNotFoundErr("id", "记忆不存在或当前不可见")
	}
	if rows[0].Kind != "knowledge" {
		det := &dto.ReadError{
			Stage: "validate", Outcome: "not_applied", Cause: gorm.ErrInvalidData,
			Issues: []dto.ReadIssue{{ObjectType: "knowledge", Path: "id", Reason: fmt.Sprintf("目标记忆类型为 %s，与 knowledge 接口不匹配", rows[0].Kind)}},
		}
		return nil, apperr.WithDetails(apperr.New(apperr.CodeMemoryKindMismatch, "记忆类型不匹配", gorm.ErrInvalidData), det)
	}

	var detail *knowledge.Knowledge
	var data []byte
	for attempt := 0; attempt < 3; attempt++ {
		detail, err = s.knowledge.Get(ctx, nil, id)
		if err != nil {
			return nil, err
		}
		data, err = s.docStore.ReadFile(ctx, detail.DocumentPath)
		if err != nil {
			wrapped := apperr.New(apperr.CodeDocumentStoreError, "知识文档存储异常", err)
			det := &dto.ReadError{
				Stage: "read_document", Outcome: "not_applied", Cause: wrapped,
				Issues: []dto.ReadIssue{{ObjectType: "knowledge", Path: "id", Reason: "读取知识文档内容失败"}},
			}
			return nil, apperr.WithDetails(wrapped, det)
		}
		actualHash := fmt.Sprintf("sha256:%x", sha256.Sum256(data))
		if detail.ContentHash == actualHash {
			return &dto.KnowledgeContentResponse{
				MemoryID:         id,
				Title:            detail.Title,
				DocumentRevision: detail.DocumentRevision,
				ContentHash:      detail.ContentHash,
				Content:          string(data),
				SizeBytes:        int64(len(data)),
			}, nil
		}
	}

	mismatchErr := apperr.New(apperr.CodeDocumentStoreError, "知识文档存储异常", apperr.ErrDocumentStore)
	det := &dto.ReadError{
		Stage: "read_document", Outcome: "not_applied", Cause: mismatchErr,
		Issues: []dto.ReadIssue{{ObjectType: "knowledge", Path: "id", Reason: "文档正文与记录指纹不一致"}},
	}
	return nil, apperr.WithDetails(mismatchErr, det)
}
