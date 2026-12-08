package service

import (
	"context"
	"errors"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/delete/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/docstore"
)

func TestMemorySoftDelete(t *testing.T) {
	m1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	m2 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000012")
	mOther := uuid.MustParse("019b6fc0-0000-7000-8000-000000000099")

	// 150 条直连边（第 0 条为 evolution），验证无 100 行截断且分片 100+50 软删
	incident := make([]link.Link, 150)
	for i := range incident {
		cat := "related"
		desc := "关联"
		if i == 0 {
			cat = "evolution"
			desc = "补充说明"
		}
		incident[i] = link.Link{
			ID: uuid.Must(uuid.NewV7()), FromKind: "memory", FromRef: mOther,
			ToKind: "memory", ToRef: m1, Category: cat, Description: desc, Status: "active",
		}
	}

	db, tx := newDeleteTestDB(t)
	var ops []string
	var linkBatchSizes []int
	if err := db.Callback().Query().After("gorm:query").Register("test:q", func(d *gorm.DB) {
		if tx.commits > 0 {
			if d.Statement.ConnPool == tx {
				t.Fatal("写后读取不得复用事务")
			}
			return
		}
		if d.Statement.ConnPool != tx {
			t.Fatal("软删除查询必须复用事务")
		}
		ops = append(ops, "Q:"+d.Statement.Table)
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			*dest = []memory.Memory{
				{ID: m1, Kind: "event", Status: "active"},
				{ID: m2, Kind: "rule", Status: "deleted"}, // 已 deleted 仍幂等成功
			}
		case *[]link.Link:
			if strings.Contains(d.Statement.SQL.String(), "status <>") {
				*dest = incident
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Update().After("gorm:update").Register("test:u", func(d *gorm.DB) {
		if d.Statement.ConnPool != tx {
			t.Fatal("软删除更新必须复用事务")
		}
		ops = append(ops, "U:"+d.Statement.Table)
		if d.Statement.Table == "link" {
			var chunkLen int
			for _, v := range d.Statement.Vars {
				if _, ok := v.(uuid.UUID); ok {
					chunkLen++
				}
			}
			linkBatchSizes = append(linkBatchSizes, chunkLen)
			d.RowsAffected = int64(chunkLen)
			return
		}
		d.RowsAffected = 2
	}); err != nil {
		t.Fatal(err)
	}

	svc := newTestMemoryDeleteService(db, nil)
	resp, err := svc.SoftDelete(context.Background(), []uuid.UUID{m2, m1})
	if err != nil {
		t.Fatalf("SoftDelete 失败: %v", err)
	}
	if tx.commits != 1 || tx.rollbacks != 0 {
		t.Fatalf("事务应提交 1 次: %+v", tx)
	}
	if len(resp.DeletedIDs) != 2 || resp.DeletedIDs[0] != m2 || resp.DeletedIDs[1] != m1 {
		t.Fatalf("deleted_ids 应保持输入顺序: %v", resp.DeletedIDs)
	}
	if len(resp.CascadedLinkIDs) != 150 || len(linkBatchSizes) != 2 || linkBatchSizes[0] != 100 || linkBatchSizes[1] != 50 {
		t.Fatalf("直连边应分片 100+50 删除: total=%d chunks=%v", len(resp.CascadedLinkIDs), linkBatchSizes)
	}
	if len(resp.BrokenEvolutionLinks) != 1 || resp.BrokenEvolutionLinks[0].ID != incident[0].ID || resp.BrokenEvolutionLinks[0].Description != "补充说明" {
		t.Fatalf("broken_evolution_links 摘要不正确: %+v", resp.BrokenEvolutionLinks)
	}
	expectedOrder := []string{"Q:memory", "Q:link", "U:link", "U:link", "U:memory"}
	if strings.Join(ops, ",") != strings.Join(expectedOrder, ",") {
		t.Fatalf("加锁/写顺序异常: got=%v want=%v", ops, expectedOrder)
	}

	// 缺失 ID 整批回滚且返回 200001
	db2, tx2 := newDeleteTestDB(t)
	_ = db2.Callback().Query().After("gorm:query").Register("test:missing", func(d *gorm.DB) {
		if dest, ok := d.Statement.Dest.(*[]memory.Memory); ok {
			*dest = []memory.Memory{{ID: m1, Kind: "event", Status: "active"}}
		}
	})
	svc2 := newTestMemoryDeleteService(db2, nil)
	_, err = svc2.SoftDelete(context.Background(), []uuid.UUID{m1, m2})
	code, _, details, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
	det, ok := details.(*dto.DeleteError)
	if code != apperr.CodeMemoryNotFound || !ok || det.Outcome != "rolled_back" || tx2.rollbacks != 1 || tx2.commits != 0 ||
		len(det.Issues) != 1 || det.Issues[0].Path != "ids[1]" {
		t.Fatalf("缺失 memory 期望 200001 + ids[1] + rolled_back: code=%d det=%#v tx=%+v", code, det, tx2)
	}
}

func TestMemoryHardDeleteNonKnowledgeAndFallback(t *testing.T) {
	m1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	m2 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000012")
	l1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000021")

	db, tx := newDeleteTestDB(t)
	var deletes []string
	if err := db.Callback().Query().After("gorm:query").Register("test:q", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			*dest = []memory.Memory{
				{ID: m1, Kind: "event", Status: "deleted"},
				{ID: m2, Kind: "rule", Status: "active"},
			}
		case *[]link.Link:
			if strings.Contains(d.Statement.SQL.String(), "status") {
				t.Fatal("硬删除查直连边不应过滤 status")
			}
			*dest = []link.Link{{ID: l1, FromKind: "memory", FromRef: m1, ToKind: "memory", ToRef: m2, Category: "related"}}
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Delete().After("gorm:delete").Register("test:d", func(d *gorm.DB) {
		if d.Statement.ConnPool != tx {
			t.Fatal("硬删除必须复用事务")
		}
		deletes = append(deletes, d.Statement.Table)
		if d.Statement.Table == "memory" {
			d.RowsAffected = 2
		} else {
			d.RowsAffected = 1
		}
	}); err != nil {
		t.Fatal(err)
	}

	svc := newTestMemoryDeleteService(db, nil)
	resp, err := svc.HardDelete(context.Background(), []uuid.UUID{m1, m2})
	if err != nil {
		t.Fatalf("非 knowledge 硬删除失败: %v", err)
	}
	if tx.commits != 1 || resp.DocumentRevision != "" {
		t.Fatalf("期望提交 1 次且无 document_revision: tx=%+v resp=%+v", tx, resp)
	}
	if len(deletes) != 4 || deletes[0] != "link" || deletes[3] != "memory" {
		t.Fatalf("物理删除顺序异常: %v", deletes)
	}

	// 并发窗口：无锁预读未发现 knowledge，但加 FOR UPDATE 后查出 knowledge 且 docStore==nil -> 900002 且回滚
	dbRace, txRace := newDeleteTestDB(t)
	_ = dbRace.Callback().Query().After("gorm:query").Register("test:race", func(d *gorm.DB) {
		if dest, ok := d.Statement.Dest.(*[]memory.Memory); ok {
			if d.Statement.ConnPool != txRace {
				*dest = []memory.Memory{{ID: m1, Kind: "event"}}
			} else {
				*dest = []memory.Memory{{ID: m1, Kind: "knowledge"}}
			}
		}
	})
	_, err = newTestMemoryDeleteService(dbRace, nil).HardDelete(context.Background(), []uuid.UUID{m1})
	code, _, _, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
	if code != apperr.CodeServiceUnavailable || txRace.rollbacks != 1 || txRace.commits != 0 {
		t.Fatalf("预读未见但锁后发现 knowledge 且 docStore=nil 期望 900002 + 回滚: code=%d tx=%+v err=%v", code, txRace, err)
	}

	// 并发窗口：预读未见 knowledge，锁后发现 knowledge 且 docStore!=nil -> 退回第一事务后拿 docstore 锁重试成功
	rootRetry := t.TempDir()
	retryStore, err := docstore.NewLocalGitStore(docstore.StoreConfig{RootDir: rootRetry, MaxFileBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	dbRetry, txRetry := newDeleteTestDB(t)
	_ = dbRetry.Callback().Query().After("gorm:query").Register("test:retry_q", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			if d.Statement.ConnPool != txRetry {
				*dest = []memory.Memory{{ID: m1, Kind: "event"}}
			} else {
				*dest = []memory.Memory{{ID: m1, Kind: "knowledge"}}
			}
		case *[]knowledge.Knowledge:
			*dest = []knowledge.Knowledge{{MemoryID: m1, DocumentPath: "raw/orphan.md"}}
		}
	})
	_ = dbRetry.Callback().Delete().After("gorm:delete").Register("test:retry_d", func(d *gorm.DB) {
		d.RowsAffected = 1
	})
	if _, err := newTestMemoryDeleteService(dbRetry, retryStore).HardDelete(context.Background(), []uuid.UUID{m1}); err != nil || txRetry.rollbacks != 1 || txRetry.commits != 1 {
		t.Fatalf("锁后发现 knowledge 重试路径失败: err=%v tx=%+v", err, txRetry)
	}
}

func TestMemoryHardDeleteWithKnowledge(t *testing.T) {
	m1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	docRel := "guides/mem.md"

	setupStore := func(t *testing.T) (string, *docstore.LocalGitStore, string) {
		t.Helper()
		root := t.TempDir()
		store, err := docstore.NewLocalGitStore(docstore.StoreConfig{RootDir: root, MaxFileBytes: 1024})
		if err != nil {
			t.Fatal(err)
		}
		staged, err := store.Stage(context.Background(), "mem.md", strings.NewReader("knowledge body"))
		if err != nil {
			t.Fatal(err)
		}
		defer staged.Cleanup()
		p := docRel
		cs, err := store.BeginCommit(context.Background(), staged, &p)
		if err != nil {
			t.Fatal(err)
		}
		rev := cs.Saved().DocumentRevision
		_ = cs.Close()
		return root, store, rev
	}

	registerKnowledgeDB := func(t *testing.T, db *gorm.DB, tx *deleteTestTx, failMemoryDelete bool) {
		t.Helper()
		_ = db.Callback().Query().After("gorm:query").Register("test:kq", func(d *gorm.DB) {
			switch dest := d.Statement.Dest.(type) {
			case *[]memory.Memory:
				*dest = []memory.Memory{{ID: m1, Kind: "knowledge", Status: "active"}}
			case *[]knowledge.Knowledge:
				*dest = []knowledge.Knowledge{{MemoryID: m1, DocumentPath: docRel}}
			}
		})
		_ = db.Callback().Delete().After("gorm:delete").Register("test:kd", func(d *gorm.DB) {
			if failMemoryDelete && d.Statement.Table == "memory" {
				_ = d.AddError(errors.New("pg delete failed"))
				return
			}
			d.RowsAffected = 1
		})
	}

	// 1. docStore == nil 时拒绝硬删 knowledge -> 900002 且不开写事务
	dbNoStore, txNoStore := newDeleteTestDB(t)
	registerKnowledgeDB(t, dbNoStore, txNoStore, false)
	_, err := newTestMemoryDeleteService(dbNoStore, nil).HardDelete(context.Background(), []uuid.UUID{m1})
	code, _, _, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
	if code != apperr.CodeServiceUnavailable || txNoStore.begins != 0 {
		t.Fatalf("无 docStore 硬删 knowledge 期望 900002 且未开写事务: code=%d begins=%d", code, txNoStore.begins)
	}

	// 2. 正常硬删 knowledge 生成 git rm 提交并返回新 revision
	root, store, initialRev := setupStore(t)
	dbOK, txOK := newDeleteTestDB(t)
	registerKnowledgeDB(t, dbOK, txOK, false)
	resp, err := newTestMemoryDeleteService(dbOK, store).HardDelete(context.Background(), []uuid.UUID{m1})
	if err != nil {
		t.Fatalf("硬删 knowledge 失败: %v", err)
	}
	if resp.DocumentRevision == "" || resp.DocumentRevision == initialRev || txOK.commits != 1 {
		t.Fatalf("期望返回新 Git revision 并提交 PG: resp=%+v tx=%+v", resp, txOK)
	}
	if _, statErr := os.Lstat(filepath.Join(root, docRel)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("工作区文件应已删除, got %v", statErr)
	}

	// 图阶段失败不能恢复已提交的知识文件删除，也不能重跑 PG。
	t.Run("图失败保留文件删除", func(t *testing.T) {
		graphRoot, graphStore, _ := setupStore(t)
		graphDB, graphTx := newDeleteTestDB(t)
		registerKnowledgeDB(t, graphDB, graphTx, false)
		svc := newTestMemoryDeleteService(graphDB, graphStore)
		svc.graph = &testGraphWriter{err: errors.New("graph unavailable")}
		_, err := svc.HardDelete(context.Background(), []uuid.UUID{m1})
		code, _, _, _ := apperr.Resolve(err, 200001)
		_, statErr := os.Stat(filepath.Join(graphRoot, docRel))
		if code != 900005 || !errors.Is(statErr, os.ErrNotExist) || graphTx.begins != 1 || graphTx.commits != 1 || graphTx.rollbacks != 0 {
			t.Fatalf("图失败不得恢复文件或重放 PG: %v stat=%v tx=%+v", err, statErr, graphTx)
		}
	})

	// 3. docstore.Commit 失败 -> 回滚 PG 并返回 900006
	_, storeFailDoc, _ := setupStore(t)
	spyFailDoc := &spyDocStore{DocumentStore: storeFailDoc, commitErr: errors.Join(apperr.ErrDocumentStore, errors.New("git boom"))}
	dbFailDoc, txFailDoc := newDeleteTestDB(t)
	registerKnowledgeDB(t, dbFailDoc, txFailDoc, false)
	_, err = newTestMemoryDeleteService(dbFailDoc, spyFailDoc).HardDelete(context.Background(), []uuid.UUID{m1})
	code, _, details, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
	det, ok := details.(*dto.DeleteError)
	if code != apperr.CodeDocumentStoreError || !ok || det.Outcome != "rolled_back" || txFailDoc.rollbacks != 1 || txFailDoc.commits != 0 {
		t.Fatalf("docstore.Commit 失败期望 900006 + PG 回滚: code=%d det=%#v tx=%+v", code, det, txFailDoc)
	}

	// 4. PG Commit 返回 unknown -> 保留 Git 提交，不调 Rollback
	rootUnk, storeUnk, revUnk := setupStore(t)
	spyUnk := &spyDocStore{DocumentStore: storeUnk}
	dbUnk, txUnk := newDeleteTestDB(t)
	txUnk.commitErr = errors.New("commit connection lost")
	registerKnowledgeDB(t, dbUnk, txUnk, false)
	_, err = newTestMemoryDeleteService(dbUnk, spyUnk).HardDelete(context.Background(), []uuid.UUID{m1})
	code, _, details, _ = apperr.Resolve(err, apperr.CodeMemoryNotFound)
	det, ok = details.(*dto.DeleteError)
	if code != apperr.CodeDatabaseError || !ok || det.Outcome != "unknown" || len(det.IDs) == 0 || spyUnk.lastSession.rollbacks != 0 {
		t.Fatalf("PG Commit unknown 不得回滚 Git: code=%d det=%#v rollbacks=%d", code, det, spyUnk.lastSession.rollbacks)
	}
	cmd := exec.Command("git", "-C", rootUnk, "rev-parse", "HEAD")
	headBytes, _ := cmd.Output()
	if strings.TrimSpace(string(headBytes)) == revUnk {
		t.Fatalf("PG unknown 时应保留已执行的 git rm 提交")
	}

	// 5. PG 提交前写失败 -> PG 回滚且调 session.Rollback
	rootPre, storePre, _ := setupStore(t)
	spyPre := &spyDocStore{DocumentStore: storePre}
	dbPre, txPre := newDeleteTestDB(t)
	registerKnowledgeDB(t, dbPre, txPre, true)
	_, err = newTestMemoryDeleteService(dbPre, spyPre).HardDelete(context.Background(), []uuid.UUID{m1})
	if err == nil || txPre.rollbacks != 1 || spyPre.lastSession.rollbacks != 1 {
		t.Fatalf("提交前失败应回滚 PG 并调 session.Rollback: err=%v tx=%+v rollbacks=%d", err, txPre, spyPre.lastSession.rollbacks)
	}
	if _, statErr := os.ReadFile(filepath.Join(rootPre, docRel)); statErr != nil {
		t.Fatalf("文件应完整保留: %v", statErr)
	}

	// 6. docstore.Commit 返回 ErrCompensationIncomplete -> 即使 PG 回滚成功也必须保留 outcome="unknown" 与 IDs
	_, storeCompInc, _ := setupStore(t)
	spyCompInc := &spyDocStore{
		DocumentStore: storeCompInc,
		commitErr:     errors.Join(apperr.ErrDocumentStore, apperr.ErrCompensationIncomplete, errors.New("partial git rm")),
	}
	dbCompInc, txCompInc := newDeleteTestDB(t)
	registerKnowledgeDB(t, dbCompInc, txCompInc, false)
	_, err = newTestMemoryDeleteService(dbCompInc, spyCompInc).HardDelete(context.Background(), []uuid.UUID{m1})
	code, _, details, _ = apperr.Resolve(err, apperr.CodeMemoryNotFound)
	det, ok = details.(*dto.DeleteError)
	if code != apperr.CodeDocumentStoreError || !ok || det.Outcome != "unknown" || len(det.IDs) == 0 || txCompInc.rollbacks != 1 || spyCompInc.lastSession.rollbacks != 0 {
		t.Fatalf("Commit 补偿失败期望 900006 + unknown + IDs: code=%d det=%#v tx=%+v err=%v", code, det, txCompInc, err)
	}
}

func TestMemoryDeleteServiceGraphFailureDoesNotRepeatPG(t *testing.T) {
	db, tx := newDeleteTestDB(t)
	id := uuid.Must(uuid.NewV7())
	if err := db.Callback().Query().After("gorm:query").Register("test:graph_read", func(d *gorm.DB) {
		if tx.commits == 0 {
			if v, ok := d.Statement.Dest.(*[]memory.Memory); ok {
				*v = []memory.Memory{{ID: id, Kind: "event", Status: "active"}}
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Delete().After("gorm:delete").Register("test:graph_delete", func(d *gorm.DB) { d.RowsAffected = 1 }); err != nil {
		t.Fatal(err)
	}
	g := &testGraphWriter{err: errors.New("private connection"), exec: func(q string, p map[string]any) {
		if tx.commits != 1 || !strings.Contains(q, "DETACH DELETE n") || p["id"] != id.String() {
			t.Fatalf("应仅在提交后删除目标节点: %s %v %+v", q, p, tx)
		}
	}}
	svc := newTestMemoryDeleteService(db, nil)
	svc.graph = g
	_, err := svc.HardDelete(context.Background(), []uuid.UUID{id})
	code, _, _, _ := apperr.Resolve(err, 100004)
	if code != 900005 || tx.begins != 1 || tx.commits != 1 || tx.rollbacks != 0 || g.calls != 1 {
		t.Fatalf("图失败不得触发 PG 重放: err=%v tx=%+v calls=%d", err, tx, g.calls)
	}
}

func TestMemoryDeleteServiceDomainSidecarKeepsNode(t *testing.T) {
	db, _ := newDeleteTestDB(t)
	id := uuid.Must(uuid.NewV7())
	hasDetail := true
	if err := db.Callback().Query().After("gorm:query").Register("test:sidecar_state", func(d *gorm.DB) {
		switch v := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			*v = []memory.Memory{{ID: id, Kind: "event", Status: "active"}}
		case *[]event.Event:
			if hasDetail {
				*v = []event.Event{{MemoryID: id, Content: "旧内容"}}
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	g := &testGraphWriter{exec: func(q string, p map[string]any) {
		if !strings.Contains(q, "MERGE (n:Memory") {
			t.Fatal("副表删除不能删除记忆节点")
		}
		if value, exists := p["props"].(map[string]any)["content"]; !exists || value != nil {
			t.Fatal("旧副表属性未清除")
		}
	}}
	svc := newTestMemoryDeleteService(db, nil)
	svc.graph = g
	if err := svc.RunDomainEventWrite(context.Background(), func() []uuid.UUID { return []uuid.UUID{id} }, func() error {
		hasDetail = false
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if g.calls != 1 {
		t.Fatalf("应更新原记忆节点: %d", g.calls)
	}
}

func TestMemoryDeleteServiceDomainPartialDeleteKeepsLinkDetails(t *testing.T) {
	db, _ := newDeleteTestDB(t)
	id, missing, edgeID := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	exists := true
	if err := db.Callback().Query().After("gorm:query").Register("test:partial_dangling", func(d *gorm.DB) {
		switch v := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			if exists {
				*v = []memory.Memory{{ID: id, Kind: "event", Status: "active"}}
			}
		case *[]link.Link:
			*v = []link.Link{{ID: edgeID, FromKind: "memory", FromRef: id, ToKind: "memory", ToRef: missing}}
		}
	}); err != nil {
		t.Fatal(err)
	}
	svc := newTestMemoryDeleteService(db, nil)
	err := svc.RunDomainMemoryWrite(context.Background(), func() []uuid.UUID { return []uuid.UUID{id, missing} }, func() error {
		exists = false
		return gorm.ErrRecordNotFound
	})
	code, _, details, _ := apperr.Resolve(err, 200001)
	d, ok := details.(*apperr.WriteResultDetails)
	if code != 200001 || !ok || d.PGOutcome != "partial" || len(d.LinkIDs) != 1 || d.LinkIDs[0] != edgeID || !strings.Contains(d.Suggestion, "悬空关系") {
		t.Fatalf("部分成功不得丢失已识别的悬空关系和提示: code=%d details=%+v", code, details)
	}
}

func TestMemoryDeleteServiceDomainHardDeleteReportsLinks(t *testing.T) {
	db, _ := newDeleteTestDB(t)
	id, edgeID, other := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	exists := true
	if err := db.Callback().Query().After("gorm:query").Register("test:dangling", func(d *gorm.DB) {
		switch v := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			if exists {
				*v = []memory.Memory{{ID: id, Kind: "event", Status: "active"}}
			}
		case *[]link.Link:
			*v = []link.Link{{ID: edgeID, FromKind: "memory", FromRef: id, ToKind: "memory", ToRef: other, Status: "active"}}
		}
	}); err != nil {
		t.Fatal(err)
	}
	g := &testGraphWriter{}
	svc := newTestMemoryDeleteService(db, nil)
	svc.graph = g
	err := svc.RunDomainMemoryWrite(context.Background(), func() []uuid.UUID { return []uuid.UUID{id} }, func() error {
		exists = false
		return nil
	})
	code, _, details, _ := apperr.Resolve(err, 200001)
	if code != 900005 || g.calls != 1 {
		t.Fatalf("PG 悬空关系不得被宣称完全同步: %v calls=%d", err, g.calls)
	}
	d, ok := details.(*apperr.WriteResultDetails)
	if !ok || len(d.LinkIDs) != 1 || d.LinkIDs[0] != edgeID {
		t.Fatalf("缺少悬空边 ID: %+v", d)
	}
}
