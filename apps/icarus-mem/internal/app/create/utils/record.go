package utils

import (
	"context"
	"fmt"
	"sort"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/entity"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

// ResolveRecordDecayDays 按生命周期策略返回默认半衰期（单位天）；nil 表示不衰减。
func ResolveRecordDecayDays(kind, _ string) *float32 {
	switch kind {
	case "event":
		v := float32(14)
		return &v
	case "knowledge":
		v := float32(90)
		return &v
	case "rule", "entity":
		return nil
	default:
		return nil
	}
}

func ValidateRecordEndpointsInTx(
	ctx context.Context,
	tx *gorm.DB,
	memorySvc *memory.MemoryService,
	channelSvc *channel.ChannelService,
	entitySvc *entity.EntityService,
	linkSvc *link.LinkService,
	channelID uuid.UUID,
	topObjectType string,
	links []dto.RecordLinkPlan,
	linkPathPrefix string,
) error {
	memSet := make(map[uuid.UUID]bool)
	memIDs := make([]uuid.UUID, 0)
	addMem := func(ep dto.RecordEndpointTarget) {
		if !ep.IsLocal && !memSet[ep.MemoryID] {
			memSet[ep.MemoryID] = true
			memIDs = append(memIDs, ep.MemoryID)
		}
	}
	for _, p := range links {
		addMem(p.From)
		addMem(p.To)
	}
	sort.Slice(memIDs, func(i, j int) bool { return memIDs[i].String() < memIDs[j].String() })

	// 固定锁序：先 memory（UUID 升序分片），再 channel（UUID 升序）。
	activeMem := make(map[uuid.UUID]memory.Memory, len(memIDs))
	for _, chunk := range ChunkUUIDs(memIDs, 100) {
		found, err := memorySvc.GetBatchActiveForShare(ctx, tx, chunk)
		if err != nil {
			return err
		}
		for _, m := range found {
			activeMem[m.ID] = m
		}
	}

	foundCh, err := channelSvc.GetBatchActiveForShare(ctx, tx, []uuid.UUID{channelID})
	if err != nil {
		return err
	}
	channelActive := len(foundCh) == 1 && foundCh[0].ID == channelID

	missingIssues := make([]dto.CreateIssue, 0)
	missingChannel := false
	missingMemory := false
	if !channelActive {
		missingChannel = true
		missingIssues = append(missingIssues, dto.CreateIssue{
			ObjectType: topObjectType,
			Path:       "channel_id",
			Reason:     "引用的 channel 不存在或非活跃状态",
			Suggestion: "确认 channel 已创建且处于 active 状态后重试",
		})
	}
	for _, p := range links {
		if !p.From.IsLocal {
			if _, ok := activeMem[p.From.MemoryID]; !ok {
				missingMemory = true
				idx := p.Index
				missingIssues = append(missingIssues, dto.CreateIssue{
					ObjectType: "link",
					Index:      &idx,
					Path:       fmt.Sprintf("%s[%d].from.memory_id", linkPathPrefix, p.Index),
					Reason:     "引用的 memory 端点不存在或非活跃状态",
					Suggestion: "确认端点已创建且处于 active 状态后重试",
				})
			}
		}
		if !p.To.IsLocal {
			if _, ok := activeMem[p.To.MemoryID]; !ok {
				missingMemory = true
				idx := p.Index
				missingIssues = append(missingIssues, dto.CreateIssue{
					ObjectType: "link",
					Index:      &idx,
					Path:       fmt.Sprintf("%s[%d].to.memory_id", linkPathPrefix, p.Index),
					Reason:     "引用的 memory 端点不存在或非活跃状态",
					Suggestion: "确认端点已创建且处于 active 状态后重试",
				})
			}
		}
	}
	if len(missingIssues) > 0 {
		code := apperr.CodeResourceNotFound
		msg := "关联端点或 channel 不存在"
		if missingMemory && !missingChannel {
			code = apperr.CodeMemoryNotFound
			msg = "记忆不存在"
		}
		return apperr.WithDetails(
			apperr.New(code, msg, gorm.ErrRecordNotFound),
			&dto.CreateError{
				Stage:   "validate",
				Outcome: "not_applied",
				Issues:  missingIssues,
				Cause:   gorm.ErrRecordNotFound,
			},
		)
	}

	if entitySvc != nil {
		attrIssues := make([]dto.CreateIssue, 0)
		needEntitySet := make(map[uuid.UUID]bool)
		needEntityIDs := make([]uuid.UUID, 0)
		for _, p := range links {
			if p.Category != "attribute" {
				continue
			}
			if !p.From.IsLocal {
				if activeMem[p.From.MemoryID].Kind != "entity" {
					idx := p.Index
					attrIssues = append(attrIssues, dto.CreateIssue{
						ObjectType: "link",
						Index:      &idx,
						Path:       fmt.Sprintf("%s[%d].from", linkPathPrefix, p.Index),
						Reason:     "attribute 关系的起点必须是实体记忆",
						Suggestion: "将 node_type=entity 的记忆设为 from",
					})
				} else if !needEntitySet[p.From.MemoryID] {
					needEntitySet[p.From.MemoryID] = true
					needEntityIDs = append(needEntityIDs, p.From.MemoryID)
				}
			}
			if !p.To.IsLocal {
				if activeMem[p.To.MemoryID].Kind != "entity" {
					idx := p.Index
					attrIssues = append(attrIssues, dto.CreateIssue{
						ObjectType: "link",
						Index:      &idx,
						Path:       fmt.Sprintf("%s[%d].to", linkPathPrefix, p.Index),
						Reason:     "attribute 关系的终点必须是属性记忆",
						Suggestion: "将 node_type=attribute 的记忆设为 to",
					})
				} else if !needEntitySet[p.To.MemoryID] {
					needEntitySet[p.To.MemoryID] = true
					needEntityIDs = append(needEntityIDs, p.To.MemoryID)
				}
			}
		}

		if len(needEntityIDs) > 0 {
			sort.Slice(needEntityIDs, func(i, j int) bool { return needEntityIDs[i].String() < needEntityIDs[j].String() })
			nodeTypes := make(map[uuid.UUID]string, len(needEntityIDs))
			for _, chunk := range ChunkUUIDs(needEntityIDs, 100) {
				foundEnts, entErr := entitySvc.GetBatch(ctx, tx, chunk)
				if entErr != nil {
					return entErr
				}
				for _, e := range foundEnts {
					nodeTypes[e.MemoryID] = e.NodeType
				}
			}
			for _, p := range links {
				if p.Category != "attribute" {
					continue
				}
				if !p.From.IsLocal && activeMem[p.From.MemoryID].Kind == "entity" {
					if nodeTypes[p.From.MemoryID] != "entity" {
						idx := p.Index
						attrIssues = append(attrIssues, dto.CreateIssue{
							ObjectType: "link",
							Index:      &idx,
							Path:       fmt.Sprintf("%s[%d].from", linkPathPrefix, p.Index),
							Reason:     "attribute 关系的起点必须是 node_type=entity 的实体",
							Suggestion: "将实体本体设为 from，属性设为 to",
						})
					}
				}
				if !p.To.IsLocal && activeMem[p.To.MemoryID].Kind == "entity" {
					if nodeTypes[p.To.MemoryID] != "attribute" {
						idx := p.Index
						attrIssues = append(attrIssues, dto.CreateIssue{
							ObjectType: "link",
							Index:      &idx,
							Path:       fmt.Sprintf("%s[%d].to", linkPathPrefix, p.Index),
							Reason:     "attribute 关系的终点必须是 node_type=attribute 的属性",
							Suggestion: "将实体本体设为 from，属性设为 to",
						})
					}
				}
			}
		}
		if len(attrIssues) > 0 {
			return apperr.WithDetails(
				apperr.New(apperr.CodeInvalidArgument, "参数错误", gorm.ErrInvalidData),
				&dto.CreateError{
					Stage:   "validate",
					Outcome: "not_applied",
					Issues:  attrIssues,
					Cause:   gorm.ErrInvalidData,
				},
			)
		}
	}

	existingLinks := make([]dto.RecordLinkPlan, 0, len(links))
	existingKeys := make([]link.LinkKey, 0, len(links))
	for _, p := range links {
		if !p.From.IsLocal && !p.To.IsLocal {
			existingLinks = append(existingLinks, p)
			existingKeys = append(existingKeys, link.LinkKey{
				FromKind: "memory", FromRef: p.From.MemoryID,
				ToKind: "memory", ToRef: p.To.MemoryID,
				Category: p.Category,
			})
		}
	}
	if len(existingKeys) > 0 {
		dupSet := make(map[link.LinkKey]bool)
		for start := 0; start < len(existingKeys); start += 100 {
			end := start + 100
			if end > len(existingKeys) {
				end = len(existingKeys)
			}
			dups, dupErr := linkSvc.FindActiveDuplicates(ctx, tx, existingKeys[start:end])
			if dupErr != nil {
				return dupErr
			}
			for _, d := range dups {
				dupSet[LinkKeyOf(d)] = true
			}
		}
		if len(dupSet) > 0 {
			dupIssues := make([]dto.CreateIssue, 0, len(dupSet))
			for _, p := range existingLinks {
				k := link.LinkKey{
					FromKind: "memory", FromRef: p.From.MemoryID,
					ToKind: "memory", ToRef: p.To.MemoryID,
					Category: p.Category,
				}
				if !dupSet[k] {
					continue
				}
				idx := p.Index
				dupIssues = append(dupIssues, dto.CreateIssue{
					ObjectType: "link",
					Index:      &idx,
					Path:       fmt.Sprintf("%s[%d]", linkPathPrefix, p.Index),
					Reason:     "已存在相同的活跃关系",
					Suggestion: "复用已有活跃关系，或更换关系类别后再创建",
				})
			}
			return LinkConflictError(dupIssues)
		}
	}
	return nil
}

func ResolveRecordLinks(plans []dto.RecordLinkPlan, refIDs map[string]uuid.UUID, sourceRef string) []link.Link {
	items := make([]link.Link, len(plans))
	for i, p := range plans {
		fromID := p.From.MemoryID
		if p.From.IsLocal {
			fromID = refIDs[p.From.Ref]
		}
		toID := p.To.MemoryID
		if p.To.IsLocal {
			toID = refIDs[p.To.Ref]
		}
		srcRef := sourceRef
		items[i] = link.Link{
			FromKind:    "memory",
			FromRef:     fromID,
			ToKind:      "memory",
			ToRef:       toID,
			Category:    p.Category,
			Description: p.Description,
			Status:      "active",
			Source:      p.Source,
			SourceRef:   &srcRef,
		}
	}
	return items
}

func BuildMembershipLinks(memories []memory.Memory, channelID uuid.UUID, sourceRef string) []link.Link {
	items := make([]link.Link, len(memories))
	for i, m := range memories {
		srcRef := sourceRef
		items[i] = link.Link{
			FromKind:    "memory",
			FromRef:     m.ID,
			ToKind:      "channel",
			ToRef:       channelID,
			Category:    "membership",
			Description: "归属到当前 channel",
			Status:      "active",
			Source:      "harness",
			SourceRef:   &srcRef,
		}
	}
	return items
}

func CreateLinksInChunks(ctx context.Context, tx *gorm.DB, linkSvc *link.LinkService, items []link.Link) error {
	for start := 0; start < len(items); start += 100 {
		end := start + 100
		if end > len(items) {
			end = len(items)
		}
		if err := linkSvc.CreateBatch(ctx, tx, items[start:end]); err != nil {
			return err
		}
	}
	return nil
}
