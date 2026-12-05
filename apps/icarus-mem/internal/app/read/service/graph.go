package service

import (
	"context"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/read/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/entity"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/rule"
)

type GraphReadService struct {
	db        *gorm.DB
	memory    *memory.MemoryService
	channel   *channel.ChannelService
	event     *event.EventService
	rule      *rule.RuleService
	entity    *entity.EntityService
	knowledge *knowledge.KnowledgeService
	link      *link.LinkService
}

func NewGraphReadService(
	db *gorm.DB,
	memorySvc *memory.MemoryService,
	channelSvc *channel.ChannelService,
	eventSvc *event.EventService,
	ruleSvc *rule.RuleService,
	entitySvc *entity.EntityService,
	knowledgeSvc *knowledge.KnowledgeService,
	linkSvc *link.LinkService,
) *GraphReadService {
	return &GraphReadService{
		db: db, memory: memorySvc, channel: channelSvc, event: eventSvc,
		rule: ruleSvc, entity: entitySvc, knowledge: knowledgeSvc, link: linkSvc,
	}
}

func (s *GraphReadService) available() error {
	if s == nil || s.db == nil || s.memory == nil || s.channel == nil || s.event == nil ||
		s.rule == nil || s.entity == nil || s.knowledge == nil || s.link == nil {
		return unavailableRead("link", "未配置关系检索所需的数据库或领域服务")
	}
	return nil
}

// SearchEvolution 沿 evolution 有向边按 BFS 追溯记忆演化链，支持防环、可见性过滤与百条节点截断。
func (s *GraphReadService) SearchEvolution(ctx context.Context, req dto.EvolutionSearchRequest) (*dto.EvolutionSearchResponse, error) {
	if err := s.available(); err != nil {
		return nil, err
	}
	statuses := []string{"active"}
	if req.IncludeArchived {
		statuses = []string{"active", "archived"}
	}
	rootMap, err := fetchMemoriesByStatuses(ctx, s.memory, []uuid.UUID{req.MemoryID}, statuses)
	if err != nil {
		return nil, err
	}
	rootMem, ok := rootMap[req.MemoryID]
	if !ok {
		return nil, memoryNotFoundErr("memory_id", "记忆不存在或当前不可见")
	}

	linkDir := "both"
	switch req.Direction {
	case "forward":
		linkDir = "out"
	case "backward":
		linkDir = "in"
	}

	const maxNodes = 100
	visited := map[uuid.UUID]bool{req.MemoryID: true}
	depthByID := map[uuid.UUID]int{req.MemoryID: 0}
	allMems := []memory.Memory{rootMem}
	edgeSeen := make(map[uuid.UUID]bool)
	edges := make([]dto.EvolutionEdgeItem, 0)
	frontier := []uuid.UUID{req.MemoryID}
	truncated := false

	for step := 1; step <= req.MaxDepth && len(frontier) > 0 && !truncated; step++ {
		incident, err := s.link.FindActiveIncident(ctx, nil, "memory", frontier, []string{"evolution"}, linkDir)
		if err != nil {
			return nil, err
		}
		frontierSet := make(map[uuid.UUID]bool, len(frontier))
		for _, id := range frontier {
			frontierSet[id] = true
		}

		var candidatePeerIDs []uuid.UUID
		for _, l := range incident {
			if l.FromKind != "memory" || l.ToKind != "memory" {
				continue
			}
			if frontierSet[l.FromRef] && !visited[l.ToRef] {
				candidatePeerIDs = append(candidatePeerIDs, l.ToRef)
			}
			if frontierSet[l.ToRef] && !visited[l.FromRef] {
				candidatePeerIDs = append(candidatePeerIDs, l.FromRef)
			}
		}

		peerMap, err := fetchMemoriesByStatuses(ctx, s.memory, candidatePeerIDs, statuses)
		if err != nil {
			return nil, err
		}

		var nextFrontier []uuid.UUID
		for _, l := range incident {
			if l.FromKind != "memory" || l.ToKind != "memory" {
				continue
			}
			fromVis := visited[l.FromRef] || peerMap[l.FromRef].ID != uuid.Nil
			toVis := visited[l.ToRef] || peerMap[l.ToRef].ID != uuid.Nil
			if !fromVis || !toVis {
				continue
			}

			addPeer := func(id uuid.UUID, signedDepth int) bool {
				if visited[id] {
					return true
				}
				if len(allMems) >= maxNodes {
					truncated = true
					return false
				}
				m, exists := peerMap[id]
				if !exists {
					return false
				}
				visited[id] = true
				depthByID[id] = signedDepth
				allMems = append(allMems, m)
				nextFrontier = append(nextFrontier, id)
				return true
			}

			if frontierSet[l.FromRef] && !visited[l.ToRef] {
				parentDepth := depthByID[l.FromRef]
				nextDepth := parentDepth + 1
				if parentDepth < 0 {
					nextDepth = step
				}
				if !addPeer(l.ToRef, nextDepth) {
					break
				}
			}
			if frontierSet[l.ToRef] && !visited[l.FromRef] {
				parentDepth := depthByID[l.ToRef]
				nextDepth := parentDepth - 1
				if parentDepth > 0 {
					nextDepth = -step
				}
				if !addPeer(l.FromRef, nextDepth) {
					break
				}
			}
			if visited[l.FromRef] && visited[l.ToRef] && !edgeSeen[l.ID] {
				edgeSeen[l.ID] = true
				edges = append(edges, dto.EvolutionEdgeItem{
					ID:          l.ID,
					FromRef:     l.FromRef,
					ToRef:       l.ToRef,
					Description: l.Description,
				})
			}
		}
		frontier = nextFrontier
	}

	details, err := hydrateDetails(ctx, allMems, s.event, s.rule, s.entity, s.knowledge)
	if err != nil {
		return nil, err
	}
	nodes := make([]dto.EvolutionNodeItem, len(allMems))
	for i, m := range allMems {
		nodes[i] = dto.EvolutionNodeItem{
			Memory: memory.NewMemoryResponse(m),
			Detail: details[m.ID].Detail,
			Depth:  depthByID[m.ID],
		}
	}
	return &dto.EvolutionSearchResponse{
		RootID:    req.MemoryID,
		Truncated: truncated,
		Nodes:     nodes,
		Edges:     edges,
	}, nil
}

// SearchLinks 按 anchor_kind/anchor_id 沿活跃关系执行 1..3 跳邻居遍历。
func (s *GraphReadService) SearchLinks(ctx context.Context, req dto.LinkSearchRequest) (*dto.LinkSearchResponse, error) {
	if err := s.available(); err != nil {
		return nil, err
	}
	if req.AnchorKind == "memory" {
		mMap, err := fetchMemoriesByStatuses(ctx, s.memory, []uuid.UUID{req.AnchorID}, []string{"active"})
		if err != nil {
			return nil, err
		}
		if _, ok := mMap[req.AnchorID]; !ok {
			return nil, memoryNotFoundErr("anchor_id", "记忆不存在或非活跃状态")
		}
	} else {
		rows, err := s.channel.GetBatch(ctx, nil, []uuid.UUID{req.AnchorID})
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return nil, channelNotFoundErr("anchor_id", "主题不存在或非活跃状态")
		}
	}

	type nodeKey struct {
		kind string
		id   uuid.UUID
	}
	visited := map[nodeKey]bool{{kind: req.AnchorKind, id: req.AnchorID}: true}
	var frontierMem, frontierCh []uuid.UUID
	if req.AnchorKind == "memory" {
		frontierMem = []uuid.UUID{req.AnchorID}
	} else {
		frontierCh = []uuid.UUID{req.AnchorID}
	}

	type neighborRecord struct {
		kind  string
		mem   memory.Memory
		ch    channel.Channel
		depth int
	}
	var neighbors []neighborRecord
	edgeSeen := make(map[uuid.UUID]bool)
	edges := make([]link.LinkResponse, 0)
	truncated := false

	for step := 1; step <= req.Depth && (len(frontierMem) > 0 || len(frontierCh) > 0) && !truncated; step++ {
		var stepLinks []link.Link
		if len(frontierMem) > 0 {
			ls, err := s.link.FindActiveIncident(ctx, nil, "memory", frontierMem, req.Categories, req.Direction)
			if err != nil {
				return nil, err
			}
			stepLinks = append(stepLinks, ls...)
		}
		if len(frontierCh) > 0 {
			ls, err := s.link.FindActiveIncident(ctx, nil, "channel", frontierCh, req.Categories, req.Direction)
			if err != nil {
				return nil, err
			}
			stepLinks = append(stepLinks, ls...)
		}
		if len(stepLinks) == 0 {
			break
		}

		var peerMemIDs, peerChIDs []uuid.UUID
		for _, l := range stepLinks {
			fk := nodeKey{l.FromKind, l.FromRef}
			tk := nodeKey{l.ToKind, l.ToRef}
			if !visited[fk] {
				if l.FromKind == "memory" {
					peerMemIDs = append(peerMemIDs, l.FromRef)
				} else {
					peerChIDs = append(peerChIDs, l.FromRef)
				}
			}
			if !visited[tk] {
				if l.ToKind == "memory" {
					peerMemIDs = append(peerMemIDs, l.ToRef)
				} else {
					peerChIDs = append(peerChIDs, l.ToRef)
				}
			}
		}

		peerMemMap, err := fetchMemoriesByStatuses(ctx, s.memory, peerMemIDs, []string{"active"})
		if err != nil {
			return nil, err
		}
		peerChMap := make(map[uuid.UUID]channel.Channel)
		for _, chunk := range chunkUUIDs(uniqueUUIDSlice(peerChIDs), 100) {
			rows, err := s.channel.GetBatch(ctx, nil, chunk)
			if err != nil {
				return nil, err
			}
			for _, ch := range rows {
				peerChMap[ch.ID] = ch
			}
		}

		var nextMem, nextCh []uuid.UUID
		for _, l := range stepLinks {
			isVisible := func(k nodeKey) bool {
				if visited[k] {
					return true
				}
				if k.kind == "memory" {
					return peerMemMap[k.id].ID != uuid.Nil
				}
				return peerChMap[k.id].ID != uuid.Nil
			}
			fk := nodeKey{l.FromKind, l.FromRef}
			tk := nodeKey{l.ToKind, l.ToRef}
			if !isVisible(fk) || !isVisible(tk) {
				continue
			}

			addNode := func(k nodeKey) bool {
				if visited[k] {
					return true
				}
				if len(neighbors) >= req.Limit {
					truncated = true
					return false
				}
				visited[k] = true
				if k.kind == "memory" {
					neighbors = append(neighbors, neighborRecord{kind: "memory", mem: peerMemMap[k.id], depth: step})
					nextMem = append(nextMem, k.id)
				} else {
					neighbors = append(neighbors, neighborRecord{kind: "channel", ch: peerChMap[k.id], depth: step})
					nextCh = append(nextCh, k.id)
				}
				return true
			}
			if !addNode(fk) || !addNode(tk) {
				break
			}
			if !edgeSeen[l.ID] {
				edgeSeen[l.ID] = true
				edges = append(edges, link.NewLinkResponse(l))
			}
		}
		frontierMem = nextMem
		frontierCh = nextCh
	}

	memList := make([]memory.Memory, 0)
	for _, n := range neighbors {
		if n.kind == "memory" {
			memList = append(memList, n.mem)
		}
	}
	details, err := hydrateDetails(ctx, memList, s.event, s.rule, s.entity, s.knowledge)
	if err != nil {
		return nil, err
	}
	outNeighbors := make([]dto.LinkNeighborItem, len(neighbors))
	for i, n := range neighbors {
		if n.kind == "memory" {
			mr := memory.NewMemoryResponse(n.mem)
			outNeighbors[i] = dto.LinkNeighborItem{
				Kind:   "memory",
				Memory: &mr,
				Detail: details[n.mem.ID].Detail,
				Depth:  n.depth,
			}
		} else {
			cr := channel.NewChannelResponse(n.ch)
			outNeighbors[i] = dto.LinkNeighborItem{
				Kind:    "channel",
				Channel: &cr,
				Depth:   n.depth,
			}
		}
	}
	return &dto.LinkSearchResponse{
		AnchorKind: req.AnchorKind,
		AnchorID:   req.AnchorID,
		Truncated:  truncated,
		Neighbors:  outNeighbors,
		Edges:      edges,
	}, nil
}
