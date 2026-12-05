package service

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/read/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

func TestEvolutionAndLinkSearchTraversal(t *testing.T) {
	m1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	m2 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000012")
	m3 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000013")
	l12 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000021")
	l21 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000022")

	// 1. Evolution BFS：带环路 m1<->m2 且 m3 为 archived (include_archived=false 时跳过 m3)
	dbEv := newReadTestDB(t)
	_ = dbEv.Callback().Query().After("gorm:query").Register("test:evbfs", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			if strings.Contains(d.Statement.SQL.String(), "status IN") {
				*dest = []memory.Memory{
					{ID: m1, Kind: "event", Status: "active", Tier: "short"},
					{ID: m2, Kind: "event", Status: "active", Tier: "short"},
				}
			}
		case *[]link.Link:
			*dest = []link.Link{
				{ID: l12, FromKind: "memory", FromRef: m1, ToKind: "memory", ToRef: m2, Category: "evolution", Description: "升级", Status: "active"},
				{ID: l21, FromKind: "memory", FromRef: m2, ToKind: "memory", ToRef: m1, Category: "evolution", Description: "回环", Status: "active"},
				{ID: uuid.Must(uuid.NewV7()), FromKind: "memory", FromRef: m2, ToKind: "memory", ToRef: m3, Category: "evolution", Description: "归档版本", Status: "active"},
			}
		case *[]event.Event:
			*dest = []event.Event{
				{MemoryID: m1, Content: "v1"},
				{MemoryID: m2, Content: "v2"},
			}
		}
	})

	evResp, err := newTestGraphReadService(dbEv).SearchEvolution(context.Background(), dto.EvolutionSearchRequest{
		MemoryID: m1, Direction: "both", MaxDepth: 5, IncludeArchived: false,
	})
	if err != nil || len(evResp.Nodes) != 2 || len(evResp.Edges) != 2 || evResp.Truncated {
		t.Fatalf("Evolution BFS 防环/可见性异常: resp=%+v err=%v", evResp, err)
	}

	// 2. LinkSearch：从 memory 出发命中 channel 邻居
	ch1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000031")
	dbLn := newReadTestDB(t)
	_ = dbLn.Callback().Query().After("gorm:query").Register("test:lnbfs", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			*dest = []memory.Memory{{ID: m1, Kind: "event", Status: "active"}}
		case *[]channel.Channel:
			*dest = []channel.Channel{{ID: ch1, Name: "工作", Status: "active"}}
		case *[]link.Link:
			*dest = []link.Link{{ID: l12, FromKind: "memory", FromRef: m1, ToKind: "channel", ToRef: ch1, Category: "membership", Status: "active"}}
		case *[]event.Event:
			*dest = []event.Event{{MemoryID: m1, Content: "v1"}}
		}
	})
	lnResp, err := newTestGraphReadService(dbLn).SearchLinks(context.Background(), dto.LinkSearchRequest{
		AnchorKind: "memory", AnchorID: m1, Direction: "out", Depth: 1, Limit: 50,
	})
	if err != nil || len(lnResp.Neighbors) != 1 || lnResp.Neighbors[0].Kind != "channel" || lnResp.Neighbors[0].Channel.ID != ch1 {
		t.Fatalf("LinkSearch 邻居命中 channel 异常: resp=%+v err=%v", lnResp, err)
	}
}

func TestEvolutionBoundariesTruncationDeletedAndArchived(t *testing.T) {
	m1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	mArch := uuid.MustParse("019b6fc0-0000-7000-8000-000000000012")
	mDel := uuid.MustParse("019b6fc0-0000-7000-8000-000000000013")
	mAfterDel := uuid.MustParse("019b6fc0-0000-7000-8000-000000000014")
	mAfterArch := uuid.MustParse("019b6fc0-0000-7000-8000-000000000015")

	// 1. include_archived=true 时穿过 archived 节点到达 mAfterArch，但在 deleted 节点断开不穿过到达 mAfterDel
	dbVis := newReadTestDB(t)
	_ = dbVis.Callback().Query().After("gorm:query").Register("test:evvis", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			want := map[uuid.UUID]bool{}
			for _, v := range d.Statement.Vars {
				if id, ok := v.(uuid.UUID); ok {
					want[id] = true
				}
			}
			var out []memory.Memory
			if want[m1] {
				out = append(out, memory.Memory{ID: m1, Kind: "event", Status: "active"})
			}
			if want[mArch] {
				out = append(out, memory.Memory{ID: mArch, Kind: "event", Status: "archived"})
			}
			if want[mAfterArch] {
				out = append(out, memory.Memory{ID: mAfterArch, Kind: "event", Status: "active"})
			}
			if want[mAfterDel] {
				out = append(out, memory.Memory{ID: mAfterDel, Kind: "event", Status: "active"})
			}
			// mDel 为 deleted，不被 status IN ('active','archived') 返回
			*dest = out
		case *[]link.Link:
			var out []link.Link
			for _, v := range d.Statement.Vars {
				if id, ok := v.(uuid.UUID); ok {
					if id == m1 {
						out = append(out,
							link.Link{ID: uuid.Must(uuid.NewV7()), FromKind: "memory", FromRef: m1, ToKind: "memory", ToRef: mArch, Category: "evolution", Status: "active"},
							link.Link{ID: uuid.Must(uuid.NewV7()), FromKind: "memory", FromRef: m1, ToKind: "memory", ToRef: mDel, Category: "evolution", Status: "active"},
						)
					} else if id == mArch {
						out = append(out, link.Link{ID: uuid.Must(uuid.NewV7()), FromKind: "memory", FromRef: mArch, ToKind: "memory", ToRef: mAfterArch, Category: "evolution", Status: "active"})
					} else if id == mDel {
						out = append(out, link.Link{ID: uuid.Must(uuid.NewV7()), FromKind: "memory", FromRef: mDel, ToKind: "memory", ToRef: mAfterDel, Category: "evolution", Status: "active"})
					}
				}
			}
			*dest = out
		case *[]event.Event:
			*dest = []event.Event{
				{MemoryID: m1, Content: "1"},
				{MemoryID: mArch, Content: "arch"},
				{MemoryID: mAfterArch, Content: "after-arch"},
			}
		}
	})
	visResp, err := newTestGraphReadService(dbVis).SearchEvolution(context.Background(), dto.EvolutionSearchRequest{
		MemoryID: m1, Direction: "forward", MaxDepth: 5, IncludeArchived: true,
	})
	if err != nil || len(visResp.Nodes) != 3 || len(visResp.Edges) != 2 {
		t.Fatalf("include_archived=true 应穿过 archived 但止于 deleted: resp=%+v err=%v", visResp, err)
	}

	// 2. 101 个可见节点截断为 100 且 truncated=true，同时验证 >100 节点 hydration 分片 (100+?)
	peers := make([]uuid.UUID, 105)
	peerSet := make(map[uuid.UUID]bool, 105)
	for i := range peers {
		peers[i] = uuid.Must(uuid.NewV7())
		peerSet[peers[i]] = true
	}
	dbTrunc := newReadTestDB(t)
	var evBatchSizes []int
	_ = dbTrunc.Callback().Query().After("gorm:query").Register("test:evtrunc", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			var out []memory.Memory
			for _, v := range d.Statement.Vars {
				if id, ok := v.(uuid.UUID); ok {
					if id == m1 || peerSet[id] {
						out = append(out, memory.Memory{ID: id, Kind: "event", Status: "active"})
					}
				}
			}
			*dest = out
		case *[]link.Link:
			var out []link.Link
			for _, p := range peers {
				out = append(out, link.Link{ID: uuid.Must(uuid.NewV7()), FromKind: "memory", FromRef: m1, ToKind: "memory", ToRef: p, Category: "evolution", Status: "active"})
			}
			*dest = out
		case *[]event.Event:
			evBatchSizes = append(evBatchSizes, len(d.Statement.Vars))
			var out []event.Event
			for _, v := range d.Statement.Vars {
				if id, ok := v.(uuid.UUID); ok {
					out = append(out, event.Event{MemoryID: id, Content: "e"})
				}
			}
			*dest = out
		}
	})
	truncResp, err := newTestGraphReadService(dbTrunc).SearchEvolution(context.Background(), dto.EvolutionSearchRequest{
		MemoryID: m1, Direction: "forward", MaxDepth: 2, IncludeArchived: false,
	})
	if err != nil || !truncResp.Truncated || len(truncResp.Nodes) != 100 || len(evBatchSizes) != 1 || evBatchSizes[0] != 100 {
		t.Fatalf("100 节点截断与分片异常: len=%d truncated=%v batches=%v err=%v", len(truncResp.Nodes), truncResp.Truncated, evBatchSizes, err)
	}
}

func TestLinkSearchOver100ChannelChunking(t *testing.T) {
	m1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	chIDs := make([]uuid.UUID, 120)
	chSet := make(map[uuid.UUID]bool, 120)
	for i := range chIDs {
		chIDs[i] = uuid.Must(uuid.NewV7())
		chSet[chIDs[i]] = true
	}

	db := newReadTestDB(t)
	var chBatchSizes []int
	_ = db.Callback().Query().After("gorm:query").Register("test:lnchunk", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			*dest = []memory.Memory{{ID: m1, Kind: "event", Status: "active"}}
		case *[]link.Link:
			var out []link.Link
			for _, cid := range chIDs {
				out = append(out, link.Link{ID: uuid.Must(uuid.NewV7()), FromKind: "memory", FromRef: m1, ToKind: "channel", ToRef: cid, Category: "membership", Status: "active"})
			}
			*dest = out
		case *[]channel.Channel:
			var cnt int
			var out []channel.Channel
			for _, v := range d.Statement.Vars {
				if id, ok := v.(uuid.UUID); ok && chSet[id] {
					cnt++
					out = append(out, channel.Channel{ID: id, Name: "ch", Status: "active"})
				}
			}
			chBatchSizes = append(chBatchSizes, cnt)
			*dest = out
		}
	})
	resp, err := newTestGraphReadService(db).SearchLinks(context.Background(), dto.LinkSearchRequest{
		AnchorKind: "memory", AnchorID: m1, Direction: "out", Depth: 1, Limit: 100,
	})
	if err != nil || !resp.Truncated || len(resp.Neighbors) != 100 || len(chBatchSizes) != 2 || chBatchSizes[0] != 100 || chBatchSizes[1] != 20 {
		t.Fatalf("超过 100 个 channel 邻居分片与截断异常: len=%d truncated=%v batches=%v err=%v", len(resp.Neighbors), resp.Truncated, chBatchSizes, err)
	}
}
