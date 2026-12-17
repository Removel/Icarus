package service

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/read/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/docstore"
)

func TestBatchGetAndKnowledgeContent(t *testing.T) {
	mEv := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	mKn := uuid.MustParse("019b6fc0-0000-7000-8000-000000000012")
	l1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000021")

	root := t.TempDir()
	store, err := docstore.NewLocalGitStore(docstore.StoreConfig{RootDir: root, MaxFileBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	docRel := "guides/doc.md"
	staged, err := store.Stage(context.Background(), "doc.md", strings.NewReader("# 标题\n正文内容"))
	if err != nil {
		t.Fatal(err)
	}
	defer staged.Cleanup()
	cs, err := store.BeginCommit(context.Background(), staged, &docRel)
	if err != nil {
		t.Fatal(err)
	}
	rev := cs.Saved().DocumentRevision
	hash := cs.Saved().ContentHash
	_ = cs.Close()

	db := newReadTestDB(t)
	_ = db.Callback().Query().After("gorm:query").Register("test:rq", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			want := map[uuid.UUID]bool{}
			for _, v := range d.Statement.Vars {
				if id, ok := v.(uuid.UUID); ok {
					want[id] = true
				}
			}
			var out []memory.Memory
			if want[mEv] {
				out = append(out, memory.Memory{ID: mEv, Kind: "event", Status: "active", Tier: "short"})
			}
			if want[mKn] {
				out = append(out, memory.Memory{ID: mKn, Kind: "knowledge", Status: "archived", Tier: "long"})
			}
			*dest = out
		case *[]event.Event:
			*dest = []event.Event{{MemoryID: mEv, Content: "事件正文"}}
		case *[]knowledge.Knowledge:
			*dest = []knowledge.Knowledge{{MemoryID: mKn, Title: "文档", Description: "摘要", DocumentPath: docRel, DocumentRevision: rev, ContentHash: hash}}
		case *knowledge.Knowledge:
			*dest = knowledge.Knowledge{MemoryID: mKn, Title: "文档", Description: "摘要", DocumentPath: docRel, DocumentRevision: rev, ContentHash: hash}
		case *[]link.Link:
			*dest = []link.Link{{ID: l1, FromKind: "memory", FromRef: mEv, ToKind: "memory", ToRef: mKn, Category: "related", Status: "active"}}
		}
	})

	svc := newTestReadService(db, store)
	resp, err := svc.BatchGet(context.Background(), dto.BatchGetRequest{
		IDs:             []uuid.UUID{mKn, mEv},
		IncludeArchived: true,
		IncludeLinks:    true,
	})
	if err != nil || len(resp.Items) != 2 || resp.Items[0].Memory.ID != mKn || resp.Items[1].Memory.ID != mEv ||
		resp.Items[0].Links == nil || len(*resp.Items[0].Links) != 1 || resp.Items[1].Links == nil || len(*resp.Items[1].Links) != 1 {
		t.Fatalf("BatchGet 失败: resp=%+v err=%v", resp, err)
	}

	// 读取 knowledge 正文
	contentResp, err := svc.GetKnowledgeContent(context.Background(), mKn, true)
	if err != nil || contentResp.MemoryID != mKn || contentResp.Content != "# 标题\n正文内容" || contentResp.DocumentRevision != rev {
		t.Fatalf("GetKnowledgeContent 失败: resp=%+v err=%v", contentResp, err)
	}

	// 非 knowledge 调 GetKnowledgeContent -> 200003
	_, err = svc.GetKnowledgeContent(context.Background(), mEv, true)
	code, _, _, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
	if code != apperr.CodeMemoryKindMismatch {
		t.Fatalf("非 knowledge 期望 200003, got %d (%v)", code, err)
	}

	// docStore == nil -> 900002
	_, err = newTestReadService(db, nil).GetKnowledgeContent(context.Background(), mKn, true)
	code, _, _, _ = apperr.Resolve(err, apperr.CodeMemoryNotFound)
	if code != apperr.CodeServiceUnavailable {
		t.Fatalf("docStore=nil 期望 900002, got %d (%v)", code, err)
	}

	// 持久化非法路径/越界大小错误必须映射为 900006 而非 100001
	dbBadPath := newReadTestDB(t)
	_ = dbBadPath.Callback().Query().After("gorm:query").Register("test:rbad", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			*dest = []memory.Memory{{ID: mKn, Kind: "knowledge", Status: "active", Tier: "long"}}
		case *knowledge.Knowledge:
			*dest = knowledge.Knowledge{MemoryID: mKn, Title: "坏路径", DocumentPath: "../bad.md", ContentHash: "sha256:00"}
		}
	})
	_, err = newTestReadService(dbBadPath, store).GetKnowledgeContent(context.Background(), mKn, false)
	code, _, _, _ = apperr.Resolve(err, apperr.CodeMemoryNotFound)
	if code != apperr.CodeDocumentStoreError {
		t.Fatalf("存储层非法路径期望 900006 而非 100001, got %d (%v)", code, err)
	}

	// 并发替换窗口导致初读旧 hash 与磁盘新字节不一致 -> 自动重试并读到一致的新版本
	stagedV2, err := store.Stage(context.Background(), "doc.md", strings.NewReader("# v2\n最新内容"))
	if err != nil {
		t.Fatal(err)
	}
	defer stagedV2.Cleanup()
	rs, err := store.BeginReplaceSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	savedV2, err := rs.Commit(context.Background(), docRel, stagedV2)
	if err != nil {
		t.Fatal(err)
	}
	_ = rs.Close()

	dbRace := newReadTestDB(t)
	kGetCalls := 0
	_ = dbRace.Callback().Query().After("gorm:query").Register("test:rrace", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			*dest = []memory.Memory{{ID: mKn, Kind: "knowledge", Status: "active", Tier: "long"}}
		case *knowledge.Knowledge:
			kGetCalls++
			if kGetCalls == 1 {
				*dest = knowledge.Knowledge{MemoryID: mKn, Title: "旧", DocumentPath: docRel, DocumentRevision: rev, ContentHash: hash}
			} else {
				*dest = knowledge.Knowledge{MemoryID: mKn, Title: "新", DocumentPath: docRel, DocumentRevision: savedV2.DocumentRevision, ContentHash: savedV2.ContentHash}
			}
		}
	})
	raceResp, err := newTestReadService(dbRace, store).GetKnowledgeContent(context.Background(), mKn, false)
	if err != nil || kGetCalls < 2 || raceResp.DocumentRevision != savedV2.DocumentRevision || raceResp.Content != "# v2\n最新内容" {
		t.Fatalf("并发替换一致性重试失败: resp=%+v calls=%d err=%v", raceResp, kGetCalls, err)
	}
}
