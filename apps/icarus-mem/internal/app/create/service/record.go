package service

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/utils"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/util"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/entity"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/rule"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/graphstore"
)

type RecordCreateService struct {
	embedder     util.Embedder
	graph        graphstore.Writer
	graphTimeout time.Duration
	db           *gorm.DB
	memory       *memory.MemoryService
	channel      *channel.ChannelService
	event        *event.EventService
	rule         *rule.RuleService
	entity       *entity.EntityService
	link         *link.LinkService
}

func NewRecordCreateService(
	db *gorm.DB,
	memorySvc *memory.MemoryService,
	channelSvc *channel.ChannelService,
	eventSvc *event.EventService,
	ruleSvc *rule.RuleService,
	entitySvc *entity.EntityService,
	linkSvc *link.LinkService,
	graph graphstore.Writer, graphTimeout time.Duration, embedder util.Embedder,
) *RecordCreateService {
	return &RecordCreateService{embedder: embedder, graph: graph, graphTimeout: graphTimeout,
		db: db, memory: memorySvc, channel: channelSvc,
		event: eventSvc, rule: ruleSvc, entity: entitySvc, link: linkSvc,
	}
}

func (s *RecordCreateService) Available() error {
	if s == nil || s.graph == nil || s.db == nil || s.memory == nil || s.channel == nil ||
		s.event == nil || s.rule == nil || s.entity == nil || s.link == nil {
		return utils.WithCreateDetails(utils.UnavailableCreate("record"))
	}
	return nil
}

// CreateRecords 在单一 PG 事务内校验端点并原子写入多种记忆、显式联系及自动归属关系。
func (s *RecordCreateService) CreateRecords(ctx context.Context, req dto.RecordCreateRequest) (*dto.RecordCreateResponse, error) {
	if err := s.Available(); err != nil {
		return nil, err
	}
	prepared, err := req.Prepare(utils.ResolveRecordDecayDays)
	if err != nil {
		return nil, utils.WithCreateDetails(err)
	}

	var texts []string
	for _, item := range prepared.Events {
		texts = append(texts, util.EventText(item.Detail))
	}
	for _, item := range prepared.Rules {
		texts = append(texts, util.RuleText(item.Detail))
	}
	for _, item := range prepared.Entities {
		texts = append(texts, util.EntityText(item.Detail))
	}
	vectors, err := util.GenerateEmbeddings(ctx, s.embedder, texts)
	if err != nil {
		return nil, utils.WithCreateDetails(&dto.CreateError{Stage: "embedding", Outcome: "not_applied", Cause: err})
	}
	offset := 0
	for i := range prepared.Events {
		prepared.Events[i].Memory.Embedding = &vectors[offset]
		offset++
	}
	for i := range prepared.Rules {
		prepared.Rules[i].Memory.Embedding = &vectors[offset]
		offset++
	}
	for i := range prepared.Entities {
		prepared.Entities[i].Memory.Embedding = &vectors[offset]
		offset++
	}
	tx := s.db.WithContext(ctx).Begin()
	if tx.Error != nil {
		return nil, utils.WithCreateDetails(&dto.CreateError{
			Stage: "begin", Outcome: "not_applied", Cause: tx.Error,
			Issues: []dto.CreateIssue{{ObjectType: "record", Path: "", Reason: "无法开启创建事务"}},
		})
	}
	closed := false
	defer func() {
		if !closed {
			_ = tx.Rollback().Error
		}
	}()

	var (
		allMemories []memory.Memory
		allLinks    []link.Link
	)
	collectIDs := func() []uuid.UUID {
		ids := make([]uuid.UUID, 0, len(allMemories)+len(allLinks))
		for _, m := range allMemories {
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

	rollbackWith := func(stage, objType, reason string, cause error) error {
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
		if hasDetails {
			if rbErr != nil {
				existing.Outcome = "unknown"
				existing.IDs = collectIDs()
				existing.Cause = errors.Join(existing.Cause, rbErr)
			}
			return utils.WithCreateDetails(cause)
		}

		failure := &dto.CreateError{
			Stage: stage, Outcome: "rolled_back", Cause: cause,
			Issues: []dto.CreateIssue{{ObjectType: objType, Reason: reason, Suggestion: "根据业务码检查冲突或存储状态后重新提交整组请求"}},
		}
		if rbErr != nil {
			failure.Outcome = "unknown"
			failure.IDs = collectIDs()
			failure.Cause = errors.Join(cause, rbErr)
			failure.Issues[0].Suggestion = "回滚结果无法确认；先按返回的 ID 核对数据库，勿直接重复创建"
		}
		return apperr.WithDetails(failure, failure)
	}

	if err := utils.ValidateRecordEndpointsInTx(
		ctx, tx, s.memory, s.channel, s.entity, s.link,
		prepared.ChannelID, "record", prepared.Links, "links",
	); err != nil {
		return nil, rollbackWith("validate", "record", "端点校验失败", err)
	}

	totalMem := len(prepared.Events) + len(prepared.Rules) + len(prepared.Entities)
	allMemories = make([]memory.Memory, 0, totalMem)
	allRefs := make([]string, 0, totalMem)
	for _, e := range prepared.Events {
		allMemories = append(allMemories, e.Memory)
		allRefs = append(allRefs, e.Ref)
	}
	for _, r := range prepared.Rules {
		allMemories = append(allMemories, r.Memory)
		allRefs = append(allRefs, r.Ref)
	}
	for _, ent := range prepared.Entities {
		allMemories = append(allMemories, ent.Memory)
		allRefs = append(allRefs, ent.Ref)
	}

	refIDs := make(map[string]uuid.UUID, totalMem)
	if totalMem > 0 {
		if err := s.memory.CreateBatch(ctx, tx, allMemories); err != nil {
			return nil, rollbackWith("write_memory", "record", "记忆元数据写入失败", err)
		}
		for i, ref := range allRefs {
			refIDs[ref] = allMemories[i].ID
		}
	}

	evtCount := len(prepared.Events)
	ruleCount := len(prepared.Rules)
	if evtCount > 0 {
		events := make([]event.Event, evtCount)
		for i, e := range prepared.Events {
			detail := e.Detail
			detail.MemoryID = allMemories[i].ID
			events[i] = detail
		}
		if err := s.event.CreateBatch(ctx, tx, events); err != nil {
			return nil, rollbackWith("write_event", "event", "event 副表写入失败", err)
		}
	}
	if ruleCount > 0 {
		rules := make([]rule.Rule, ruleCount)
		for i, r := range prepared.Rules {
			detail := r.Detail
			detail.MemoryID = allMemories[evtCount+i].ID
			rules[i] = detail
		}
		if err := s.rule.CreateBatch(ctx, tx, rules); err != nil {
			return nil, rollbackWith("write_rule", "rule", "rule 副表写入失败", err)
		}
	}
	if len(prepared.Entities) > 0 {
		ents := make([]entity.Entity, len(prepared.Entities))
		for i, ent := range prepared.Entities {
			detail := ent.Detail
			detail.MemoryID = allMemories[evtCount+ruleCount+i].ID
			ents[i] = detail
		}
		if err := s.entity.CreateBatch(ctx, tx, ents); err != nil {
			return nil, rollbackWith("write_entity", "entity", "entity 副表写入失败", err)
		}
	}

	explicitLinks := utils.ResolveRecordLinks(prepared.Links, refIDs, prepared.SourceRef)
	memberships := utils.BuildMembershipLinks(allMemories, prepared.ChannelID, prepared.SourceRef)
	allLinks = make([]link.Link, 0, len(explicitLinks)+len(memberships))
	allLinks = append(allLinks, explicitLinks...)
	allLinks = append(allLinks, memberships...)
	if len(allLinks) > 0 {
		if err := utils.CreateLinksInChunks(ctx, tx, s.link, allLinks); err != nil {
			return nil, rollbackWith("write_link", "link", "link 写入失败", err)
		}
	}

	if err := tx.Commit().Error; err != nil {
		closed = true
		failure := &dto.CreateError{
			Stage: "commit", Outcome: "unknown", IDs: collectIDs(), Cause: err,
			Issues: []dto.CreateIssue{{ObjectType: "record", Reason: "事务提交结果无法确认", Suggestion: "先按返回的 ID 核对数据库，勿直接重复创建"}},
		}
		return nil, apperr.WithDetails(failure, failure)
	}
	closed = true

	memoryIDs := make([]uuid.UUID, len(allMemories))
	for i, m := range allMemories {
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
	resp := &dto.RecordCreateResponse{
		Events:      make([]dto.RecordMemoryRefResponse, len(prepared.Events)),
		Rules:       make([]dto.RecordMemoryRefResponse, len(prepared.Rules)),
		Entities:    make([]dto.RecordMemoryRefResponse, len(prepared.Entities)),
		Links:       make([]dto.RecordLinkResultResponse, len(explicitLinks)),
		Memberships: make([]dto.RecordMembershipResponse, len(memberships)),
	}
	for i, e := range prepared.Events {
		resp.Events[i] = dto.RecordMemoryRefResponse{Ref: e.Ref, MemoryID: allMemories[i].ID}
	}
	for i, r := range prepared.Rules {
		resp.Rules[i] = dto.RecordMemoryRefResponse{Ref: r.Ref, MemoryID: allMemories[evtCount+i].ID}
	}
	for i, ent := range prepared.Entities {
		resp.Entities[i] = dto.RecordMemoryRefResponse{Ref: ent.Ref, MemoryID: allMemories[evtCount+ruleCount+i].ID}
	}
	for i := range explicitLinks {
		resp.Links[i] = dto.RecordLinkResultResponse{Index: i, ID: allLinks[i].ID}
	}
	for i, ref := range allRefs {
		resp.Memberships[i] = dto.RecordMembershipResponse{Ref: ref, ID: allLinks[len(explicitLinks)+i].ID}
	}
	return resp, nil
}

// RunDomainMemoryCreate 在原单表写入周围核对落库结果，不改变事务或文档语义。
func (s *RecordCreateService) RunDomainMemoryCreate(ctx context.Context, ids func() []uuid.UUID, write func() error) error {
	if s == nil || s.graph == nil {
		return gorm.ErrInvalidDB
	}
	return util.RunDomainWrite(ctx, s.db, s.graphTimeout, "memory", ids, write, func(graphCtx context.Context, targets []uuid.UUID) error {
		return util.WriteMemoryNodes(graphCtx, s.db, s.graph, targets)
	}, false)
}
