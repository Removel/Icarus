package service

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/read/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/read/scorer"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/util"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/entity"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/rule"
)

type SearchService struct {
	embedder  util.Embedder
	db        *gorm.DB
	memory    *memory.MemoryService
	channel   *channel.ChannelService
	event     *event.EventService
	rule      *rule.RuleService
	entity    *entity.EntityService
	knowledge *knowledge.KnowledgeService
	link      *link.LinkService
}

func NewSearchService(
	db *gorm.DB,
	memorySvc *memory.MemoryService,
	channelSvc *channel.ChannelService,
	eventSvc *event.EventService,
	ruleSvc *rule.RuleService,
	entitySvc *entity.EntityService,
	knowledgeSvc *knowledge.KnowledgeService,
	linkSvc *link.LinkService,
	embedder util.Embedder,
) *SearchService {
	return &SearchService{embedder: embedder,
		db: db, memory: memorySvc, channel: channelSvc, event: eventSvc,
		rule: ruleSvc, entity: entitySvc, knowledge: knowledgeSvc, link: linkSvc,
	}
}

func (s *SearchService) available() error {
	if s == nil || s.db == nil || s.memory == nil || s.channel == nil || s.event == nil ||
		s.rule == nil || s.entity == nil || s.knowledge == nil || s.link == nil {
		return unavailableRead("memory", "未配置检索所需的数据库或领域服务")
	}
	return nil
}

func (s *SearchService) verifyActiveChannel(ctx context.Context, channelID uuid.UUID) error {
	rows, err := s.channel.GetBatch(ctx, nil, []uuid.UUID{channelID})
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return channelNotFoundErr("channel_id", "主题不存在或非活跃状态")
	}
	return nil
}

// ChannelMemories uses the same inbound membership as Search, without ranking or graph limits.
func (s *SearchService) ChannelMemories(ctx context.Context, id uuid.UUID, req dto.ChannelPage) (*dto.ChannelMemoryPage, error) {
	if err := s.available(); err != nil {
		return nil, err
	}
	if err := s.verifyActiveChannel(ctx, id); err != nil {
		return nil, err
	}
	members, err := s.link.ChannelMembers(ctx, nil, id)
	if err != nil {
		return nil, err
	}
	scope := s.db.WithContext(ctx).Where("id IN (?)", members).Omit("embedding")
	rows, total, err := s.memory.List(ctx, scope, req.Kind, req.Status, req.Tier, req.Page, req.Limit)
	if err != nil {
		return nil, err
	}
	details, err := hydrateDetails(ctx, rows, s.event, s.rule, s.entity, s.knowledge)
	if err != nil {
		return nil, err
	}
	items := make([]dto.AggregatedMemoryItem, len(rows))
	for i, m := range rows {
		detail, ok := details[m.ID]
		if !ok {
			return nil, memoryNotFoundErr("id", "主题中的记忆详情不可用")
		}
		items[i] = dto.AggregatedMemoryItem{Memory: memory.NewMemoryResponse(m), Detail: detail.Detail}
	}
	return &dto.ChannelMemoryPage{Items: items, Total: total}, nil
}

func (s *SearchService) channelMemberIDs(ctx context.Context, channelID uuid.UUID) ([]uuid.UUID, error) {
	memberships, err := s.link.FindActiveIncident(ctx, nil, "channel", []uuid.UUID{channelID}, []string{"membership"}, "in")
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(memberships))
	for _, l := range memberships {
		if l.FromKind == "memory" {
			ids = append(ids, l.FromRef)
		}
	}
	return uniqueUUIDSlice(ids), nil
}

// ShallowRecall 围绕 channel 执行浅召回：bootstrap 加载 long/mid；turn 检索 short 与可选 1 跳非 membership 邻居。
func (s *SearchService) ShallowRecall(ctx context.Context, req dto.ShallowRecallRequest, now time.Time) (*dto.ShallowRecallResponse, error) {
	if err := s.available(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.Query) != "" {
		vectors, err := util.GenerateEmbeddings(ctx, s.embedder, []string{req.Query})
		if err != nil {
			return nil, apperr.WithDetails(err, &dto.ReadError{Stage: "embedding", Outcome: "not_applied", Cause: err})
		}
		req.QueryEmbedding = &vectors[0]
	} else {
		req.QueryEmbedding = nil
	}

	if err := s.verifyActiveChannel(ctx, req.ChannelID); err != nil {
		return nil, err
	}
	memberIDs, err := s.channelMemberIDs(ctx, req.ChannelID)
	if err != nil {
		return nil, err
	}
	if len(memberIDs) == 0 {
		return &dto.ShallowRecallResponse{ChannelID: req.ChannelID, Mode: req.Mode, Items: []dto.ScoredMemoryItem{}}, nil
	}

	tiers := []string{"long", "mid"}
	if req.Mode == "turn" {
		tiers = []string{"short"}
	}

	seeds := make([]memory.Memory, 0)
	seedSet := make(map[uuid.UUID]bool)
	for _, chunk := range chunkUUIDs(memberIDs, 100) {
		rows, err := s.memory.SearchCandidates(ctx, nil, memory.CandidateFilter{
			IDs:      chunk,
			Tiers:    tiers,
			Statuses: []string{"active"},
			Limit:    500,
		})
		if err != nil {
			return nil, err
		}
		for _, m := range rows {
			if !seedSet[m.ID] {
				seedSet[m.ID] = true
				seeds = append(seeds, m)
			}
		}
	}

	hopByID := make(map[uuid.UUID]int, len(seeds))
	allMemories := make([]memory.Memory, 0, len(seeds))
	seedIDs := make([]uuid.UUID, 0, len(seeds))
	for _, m := range seeds {
		hopByID[m.ID] = 0
		allMemories = append(allMemories, m)
		seedIDs = append(seedIDs, m.ID)
	}

	if req.Mode == "turn" && req.ExpandHops == 1 && len(seedIDs) > 0 {
		// 明确排除 membership，避免通过 channel 反向拉入无关同主题记忆。
		nonMemberCats := []string{"related", "identity", "attribute", "evolution"}
		incident, err := s.link.FindActiveIncident(ctx, nil, "memory", seedIDs, nonMemberCats, "both")
		if err != nil {
			return nil, err
		}
		var neighborIDs []uuid.UUID
		for _, item := range incident {
			if item.FromKind == "memory" && !seedSet[item.FromRef] {
				neighborIDs = append(neighborIDs, item.FromRef)
			}
			if item.ToKind == "memory" && !seedSet[item.ToRef] {
				neighborIDs = append(neighborIDs, item.ToRef)
			}
		}
		neighborMap, err := fetchMemoriesByStatuses(ctx, s.memory, neighborIDs, []string{"active"})
		if err != nil {
			return nil, err
		}
		for id, m := range neighborMap {
			if !seedSet[id] {
				hopByID[id] = 1
				allMemories = append(allMemories, m)
			}
		}
	}

	if len(allMemories) == 0 {
		return &dto.ShallowRecallResponse{ChannelID: req.ChannelID, Mode: req.Mode, Items: []dto.ScoredMemoryItem{}}, nil
	}
	details, err := hydrateDetails(ctx, allMemories, s.event, s.rule, s.entity, s.knowledge)
	if err != nil {
		return nil, err
	}

	tokens := scorer.TokenizeQuery(req.Query)
	scored := make([]dto.ScoredMemoryItem, len(allMemories))
	for i, m := range allMemories {
		det := details[m.ID]
		total, bd := scorer.ScoreMemory(m, det.TextDoc, req.Query, tokens, req.QueryEmbedding, req.VecWeight, req.TextWeight, now)
		hop := hopByID[m.ID]
		scored[i] = dto.ScoredMemoryItem{
			Memory:         memory.NewMemoryResponse(m),
			Detail:         det.Detail,
			Score:          total,
			ScoreBreakdown: bd,
			Hop:            &hop,
		}
	}
	sortScoredItems(scored)
	if len(scored) > req.TopK {
		scored = scored[:req.TopK]
	}
	return &dto.ShallowRecallResponse{ChannelID: req.ChannelID, Mode: req.Mode, Items: scored}, nil
}

// Search 执行跨全库或指定类型/主题/层级的复合语义检索（合并文本匹配与向量检索候选集）。
func (s *SearchService) Search(ctx context.Context, req dto.SearchRequest, now time.Time) (*dto.SearchResponse, error) {
	if req.Mode == "" {
		req.Mode = "hybrid"
	}
	if req.Mode != "keyword" && req.Mode != "vector" && req.Mode != "hybrid" {
		return nil, dto.InvalidArgError("memory", nil, "mode", "mode 必须是 keyword、vector 或 hybrid", "", gorm.ErrInvalidData)
	}
	if err := s.available(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.Query) == "" {
		return nil, dto.InvalidArgError("memory", nil, "query", "必须提供非空白 query", "提供检索文本", gorm.ErrInvalidData)
	}
	req.QueryEmbedding = nil
	if req.Mode != "keyword" {
		vectors, err := util.GenerateEmbeddings(ctx, s.embedder, []string{req.Query})
		if err != nil {
			return nil, apperr.WithDetails(err, &dto.ReadError{Stage: "embedding", Outcome: "not_applied", Cause: err})
		}
		req.QueryEmbedding = &vectors[0]
	}

	// 先在各副表查询中限定成员，不能让主题外记录占满文本候选窗口。
	textScope := s.db.WithContext(ctx)
	vectorScope := s.db.WithContext(ctx)
	if req.ChannelID != nil {
		if err := s.verifyActiveChannel(ctx, *req.ChannelID); err != nil {
			return nil, err
		}
		members, err := s.link.ChannelMembers(ctx, nil, *req.ChannelID)
		if err != nil {
			return nil, err
		}
		textScope = textScope.Where("memory_id IN (?)", members)
	}
	if req.EntityView != "" {
		ids, err := s.entity.ViewMemoryIDs(ctx, nil, req.EntityView)
		if err != nil {
			return nil, err
		}
		textScope = textScope.Where("memory_id IN (?)", ids)
		vectorScope = vectorScope.Where("id IN (?)", ids)
	}

	statuses := []string{"active"}
	if req.IncludeArchived {
		statuses = []string{"active", "archived"}
	}
	targetKinds := req.Kinds
	if len(targetKinds) == 0 {
		targetKinds = []string{"event", "rule", "entity", "knowledge"}
	}
	scoreQuery := req.Query
	var tokens []string
	if req.Mode == "vector" {
		scoreQuery = ""
	} else {
		tokens = scorer.TokenizeQuery(req.Query)
	}

	candidateMap := make(map[uuid.UUID]memory.Memory)

	// 若指定了 tags，先收敛出符合 tags/channel/status/tier 的知识候选全集，同时服务文本检索与向量检索。
	var taggedEligibleIDs []uuid.UUID
	if len(req.Tags) > 0 {
		taggedMap, err := s.collectEligibleFromSubtable(
			ctx,
			func(before uuid.UUID, limit int) ([]uuid.UUID, error) {
				return s.knowledge.SearchMemoryIDsPage(ctx, textScope, nil, req.Tags, nil, before, limit)
			},
			[]string{"knowledge"}, req.Tiers, statuses, 500,
		)
		if err != nil {
			return nil, err
		}
		if len(taggedMap) == 0 {
			return &dto.SearchResponse{TotalCandidates: 0, Items: []dto.ScoredMemoryItem{}}, nil
		}
		taggedEligibleIDs = make([]uuid.UUID, 0, len(taggedMap))
		for id := range taggedMap {
			taggedEligibleIDs = append(taggedEligibleIDs, id)
		}
	}

	// 1. 文本候选集（按游标分页补齐过滤后的有效候选，避免历史 deleted 或跨 channel 记录挤占名额）
	if req.Query != "" && len(tokens) > 0 {
		for _, k := range targetKinds {
			if len(req.Tags) > 0 && k != "knowledge" {
				continue
			}
			var fetchPage func(before uuid.UUID, limit int) ([]uuid.UUID, error)
			switch k {
			case "event":
				fetchPage = func(before uuid.UUID, limit int) ([]uuid.UUID, error) {
					return s.event.SearchMemoryIDsPage(ctx, textScope, tokens, nil, before, limit)
				}
			case "rule":
				fetchPage = func(before uuid.UUID, limit int) ([]uuid.UUID, error) {
					return s.rule.SearchMemoryIDsPage(ctx, textScope, tokens, nil, before, limit)
				}
			case "entity":
				fetchPage = func(before uuid.UUID, limit int) ([]uuid.UUID, error) {
					return s.entity.SearchMemoryIDsPage(ctx, textScope, tokens, nil, before, limit)
				}
			case "knowledge":
				fetchPage = func(before uuid.UUID, limit int) ([]uuid.UUID, error) {
					return s.knowledge.SearchMemoryIDsPage(ctx, textScope, tokens, req.Tags, nil, before, limit)
				}
			}
			matchedMap, err := s.collectEligibleFromSubtable(
				ctx, fetchPage, []string{k}, req.Tiers, statuses, 200,
			)
			if err != nil {
				return nil, err
			}
			for id, m := range matchedMap {
				candidateMap[id] = m
			}
		}
	}

	// 2. 向量候选集（存在 tags 时在 taggedEligibleIDs 内做语义向量排序召回）
	if req.QueryEmbedding != nil {
		var restrictIDs []uuid.UUID
		kinds := req.Kinds
		if len(req.Tags) > 0 {
			restrictIDs = taggedEligibleIDs
			kinds = []string{"knowledge"}
		} else if req.ChannelID != nil {
			var err error
			restrictIDs, err = s.channelMemberIDs(ctx, *req.ChannelID)
			if err != nil {
				return nil, err
			}
			if len(restrictIDs) == 0 {
				return &dto.SearchResponse{Items: []dto.ScoredMemoryItem{}}, nil
			}
		}

		// 主题及标签内仍按原先的分批方式召回，避免丢掉后续生命周期评分需要的记录。
		batches := [][]uuid.UUID{nil}
		if restrictIDs != nil {
			batches = chunkUUIDs(restrictIDs, 100)
		}
		for _, chunk := range batches {
			rows, err := s.memory.SearchCandidates(ctx, vectorScope, memory.CandidateFilter{
				IDs:            chunk,
				Kinds:          kinds,
				Tiers:          req.Tiers,
				Statuses:       statuses,
				QueryEmbedding: req.QueryEmbedding,
				OrderByVector:  true,
				Limit:          200,
			})
			if err != nil {
				return nil, err
			}
			for _, m := range rows {
				candidateMap[m.ID] = m
			}
		}
	}

	if len(candidateMap) == 0 {
		return &dto.SearchResponse{TotalCandidates: 0, Items: []dto.ScoredMemoryItem{}}, nil
	}

	candidates := make([]memory.Memory, 0, len(candidateMap))
	for _, m := range candidateMap {
		candidates = append(candidates, m)
	}
	details, err := hydrateDetails(ctx, candidates, s.event, s.rule, s.entity, s.knowledge)
	if err != nil {
		return nil, err
	}

	scored := make([]dto.ScoredMemoryItem, len(candidates))
	for i, m := range candidates {
		det := details[m.ID]
		total, bd := scorer.ScoreMemory(m, det.TextDoc, scoreQuery, tokens, req.QueryEmbedding, req.VecWeight, req.TextWeight, now)
		scored[i] = dto.ScoredMemoryItem{
			Memory:         memory.NewMemoryResponse(m),
			Detail:         det.Detail,
			Score:          total,
			ScoreBreakdown: bd,
		}
	}
	sortScoredItems(scored)
	totalCandidates := len(scored)
	if len(scored) > req.TopK {
		scored = scored[:req.TopK]
	}
	return &dto.SearchResponse{TotalCandidates: totalCandidates, Items: scored}, nil
}

func (s *SearchService) collectEligibleFromSubtable(
	ctx context.Context,
	fetchPage func(before uuid.UUID, limit int) ([]uuid.UUID, error),
	kinds, tiers, statuses []string,
	target int,
) (map[uuid.UUID]memory.Memory, error) {
	const pageSize = 200
	const maxPages = 10
	out := make(map[uuid.UUID]memory.Memory)
	var before uuid.UUID

	for pageNum := 0; pageNum < maxPages && len(out) < target; pageNum++ {
		rawIDs, err := fetchPage(before, pageSize)
		if err != nil {
			return nil, err
		}
		if len(rawIDs) == 0 {
			break
		}
		before = rawIDs[len(rawIDs)-1]

		for _, chunk := range chunkUUIDs(uniqueUUIDSlice(rawIDs), 100) {
			rows, err := s.memory.SearchCandidates(ctx, nil, memory.CandidateFilter{
				IDs:      chunk,
				Kinds:    kinds,
				Tiers:    tiers,
				Statuses: statuses,
				Limit:    200,
			})
			if err != nil {
				return nil, err
			}
			for _, m := range rows {
				out[m.ID] = m
			}
		}
		if len(rawIDs) < pageSize {
			break
		}
	}
	return out, nil
}

func sortScoredItems(items []dto.ScoredMemoryItem) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].Score != items[j].Score {
			return items[i].Score > items[j].Score
		}
		return items[i].Memory.ID.String() > items[j].Memory.ID.String()
	})
}
