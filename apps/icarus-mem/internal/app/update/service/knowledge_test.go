package service

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/update/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/docstore"
)

func TestKnowledgeUpdateMetadataAndFileReplace(t *testing.T) {
	m1 := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	docRel := "guides/doc.md"

	setupStore := func(t *testing.T) (string, *docstore.LocalGitStore, string) {
		t.Helper()
		root := t.TempDir()
		store, err := docstore.NewLocalGitStore(docstore.StoreConfig{RootDir: root, MaxFileBytes: 1024})
		if err != nil {
			t.Fatal(err)
		}
		staged, err := store.Stage(context.Background(), "doc.md", strings.NewReader("v1"))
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

	// 1. 纯元数据批量更新：即使 docStore == nil 也能成功
	dbMeta, txMeta := newUpdateTestDB(t)
	metaTitle := "旧标题"
	savedEmbedding := false
	_ = dbMeta.Callback().Query().After("gorm:query").Register("test:kmq", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			*dest = []memory.Memory{{ID: m1, Kind: "knowledge", Status: "active"}}
		case *[]knowledge.Knowledge:
			*dest = []knowledge.Knowledge{{MemoryID: m1, Title: metaTitle, Description: "保留摘要", DocumentPath: docRel}}
		}
	})
	_ = dbMeta.Callback().Update().After("gorm:update").Register("test:kmu", func(d *gorm.DB) {
		d.RowsAffected = 1
		if fields, ok := d.Statement.Dest.(map[string]any); ok {
			if _, ok := fields["embedding"]; ok {
				savedEmbedding = true
			}
			if title, ok := fields["title"].(string); ok {
				metaTitle = title
			}
		}
	})
	svcMeta := newTestKnowledgeUpdateService(dbMeta, nil)
	svcMeta.embedder = embedFunc(func(_ context.Context, texts []string) ([][]float32, error) {
		if len(texts) != 1 || texts[0] != "新标题 保留摘要" {
			t.Fatalf("知识更新未保留原摘要: %v", texts)
		}
		return [][]float32{{1, 2}}, nil
	})
	respBatch, err := svcMeta.UpdateBatch(context.Background(), []dto.KnowledgeUpdatePlan{
		{ID: m1, MemoryFields: map[string]any{}, DetailFields: map[string]any{"title": "新标题"}},
	})
	if err != nil || !savedEmbedding || txMeta.commits != 1 || len(respBatch) != 1 || respBatch[0].Knowledge.Title != "新标题" {
		t.Fatalf("纯元数据批量更新失败: resp=%+v err=%v tx=%+v", respBatch, err, txMeta)
	}

	// 2. 带文件替换但 docStore == nil -> 900002 且不开启事务
	dbNoStore, txNoStore := newUpdateTestDB(t)
	_, err = newTestKnowledgeUpdateService(dbNoStore, nil).UpdateOne(
		context.Background(),
		dto.KnowledgeUpdatePlan{ID: m1, MemoryFields: map[string]any{}, DetailFields: map[string]any{}},
		&UploadedKnowledgeFile{Filename: "new.md", Content: strings.NewReader("v2")},
	)
	code, _, _, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
	if code != apperr.CodeServiceUnavailable || txNoStore.begins != 0 {
		t.Fatalf("无 docStore 换文件期望 900002 且未开事务: code=%d begins=%d", code, txNoStore.begins)
	}

	// 3. 带文件替换成功 -> 覆盖文件内容、追加 Git commit、更新 document_revision & content_hash
	rootOK, storeOK, revOK := setupStore(t)
	dbOK, txOK := newUpdateTestDB(t)
	var savedRev, savedHash string
	_ = dbOK.Callback().Query().After("gorm:query").Register("test:kokq", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			*dest = []memory.Memory{{ID: m1, Kind: "knowledge", Status: "active"}}
		case *[]knowledge.Knowledge:
			rev := revOK
			if savedRev != "" {
				rev = savedRev
			}
			*dest = []knowledge.Knowledge{{MemoryID: m1, Title: "旧标题", DocumentPath: docRel, DocumentRevision: rev, ContentHash: savedHash}}
		}
	})
	_ = dbOK.Callback().Update().After("gorm:update").Register("test:koku", func(d *gorm.DB) {
		d.RowsAffected = 1
		if d.Statement.Table == "knowledge" {
			if m, ok := d.Statement.Dest.(map[string]any); ok {
				if r, ok := m["document_revision"].(string); ok {
					savedRev = r
				}
				if h, ok := m["content_hash"].(string); ok {
					savedHash = h
				}
			}
		}
	})
	respOne, err := newTestKnowledgeUpdateService(dbOK, storeOK).UpdateOne(
		context.Background(),
		dto.KnowledgeUpdatePlan{ID: m1, MemoryFields: map[string]any{}, DetailFields: map[string]any{}},
		&UploadedKnowledgeFile{Filename: "new.md", Content: strings.NewReader("v2-body")},
	)
	if err != nil || txOK.commits != 1 || respOne.Knowledge.DocumentRevision == "" || respOne.Knowledge.DocumentRevision == revOK {
		t.Fatalf("带文件更新失败: resp=%+v err=%v tx=%+v", respOne, err, txOK)
	}
	diskBytes, _ := os.ReadFile(filepath.Join(rootOK, docRel))
	if string(diskBytes) != "v2-body" {
		t.Fatalf("磁盘文件未更新: %q", diskBytes)
	}

	// 图阶段失败也必须保留已完成的新文件和 Git 提交。
	graphFailSvc := newTestKnowledgeUpdateService(dbOK, storeOK)
	graphFailSvc.graph = &testGraphWriter{err: errors.New("graph unavailable")}
	_, graphErr := graphFailSvc.UpdateOne(context.Background(), dto.KnowledgeUpdatePlan{ID: m1, MemoryFields: map[string]any{}, DetailFields: map[string]any{}}, &UploadedKnowledgeFile{Filename: "new.md", Content: strings.NewReader("v3-keep")})
	graphCode, _, _, _ := apperr.Resolve(graphErr, 200001)
	graphBody, _ := os.ReadFile(filepath.Join(rootOK, docRel))
	if graphCode != 900005 || string(graphBody) != "v3-keep" || txOK.rollbacks != 0 {
		t.Fatalf("图失败错误回退了知识文件: %v %q %+v", graphErr, graphBody, txOK)
	}

	// 4. PG 提交前写入失败 -> 触发 ReplaceSession.Rollback 无损恢复 v1 内容与 HEAD
	rootPre, storePre, revPre := setupStore(t)
	spyPre := &spyReplaceDocStore{DocumentStore: storePre}
	dbPre, txPre := newUpdateTestDB(t)
	_ = dbPre.Callback().Query().After("gorm:query").Register("test:kpreq", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			*dest = []memory.Memory{{ID: m1, Kind: "knowledge", Status: "active"}}
		case *[]knowledge.Knowledge:
			*dest = []knowledge.Knowledge{{MemoryID: m1, DocumentPath: docRel, DocumentRevision: revPre}}
		}
	})
	_ = dbPre.Callback().Update().After("gorm:update").Register("test:kpreu", func(d *gorm.DB) {
		_ = d.AddError(errors.New("pg update boom"))
	})
	_, err = newTestKnowledgeUpdateService(dbPre, spyPre).UpdateOne(
		context.Background(),
		dto.KnowledgeUpdatePlan{ID: m1, MemoryFields: map[string]any{}, DetailFields: map[string]any{}},
		&UploadedKnowledgeFile{Filename: "new.md", Content: strings.NewReader("v2-should-rollback")},
	)
	if err == nil || txPre.rollbacks != 1 || spyPre.lastSession.rollbacks != 1 {
		t.Fatalf("PG 写入失败期望回滚 PG 并调 ReplaceSession.Rollback: err=%v tx=%+v rollbacks=%d", err, txPre, spyPre.lastSession.rollbacks)
	}
	restored, _ := os.ReadFile(filepath.Join(rootPre, docRel))
	if string(restored) != "v1" {
		t.Fatalf("原文件内容未还原: %q", restored)
	}

	// 5. PG Commit unknown -> 保留新 Git commit 不调 Rollback
	rootUnk, storeUnk, revUnk := setupStore(t)
	spyUnk := &spyReplaceDocStore{DocumentStore: storeUnk}
	dbUnk, txUnk := newUpdateTestDB(t)
	txUnk.commitErr = errors.New("commit timeout")
	_ = dbUnk.Callback().Query().After("gorm:query").Register("test:kunkq", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			*dest = []memory.Memory{{ID: m1, Kind: "knowledge", Status: "active"}}
		case *[]knowledge.Knowledge:
			*dest = []knowledge.Knowledge{{MemoryID: m1, DocumentPath: docRel, DocumentRevision: revUnk}}
		}
	})
	_ = dbUnk.Callback().Update().After("gorm:update").Register("test:kunku", func(d *gorm.DB) { d.RowsAffected = 1 })
	_, err = newTestKnowledgeUpdateService(dbUnk, spyUnk).UpdateOne(
		context.Background(),
		dto.KnowledgeUpdatePlan{ID: m1, MemoryFields: map[string]any{}, DetailFields: map[string]any{}},
		&UploadedKnowledgeFile{Filename: "new.md", Content: strings.NewReader("v2-keep")},
	)
	code, _, details, _ := apperr.Resolve(err, apperr.CodeMemoryNotFound)
	det, ok := details.(*dto.UpdateError)
	if code != apperr.CodeDatabaseError || !ok || det.Outcome != "unknown" || len(det.IDs) == 0 || spyUnk.lastSession.rollbacks != 0 {
		t.Fatalf("PG unknown 不得回滚 Git: code=%d det=%#v rollbacks=%d", code, det, spyUnk.lastSession.rollbacks)
	}
	headOut, _ := exec.Command("git", "-C", rootUnk, "rev-parse", "HEAD").Output()
	if strings.TrimSpace(string(headOut)) == revUnk {
		t.Fatal("PG unknown 时应保留新 Git commit")
	}

	// 6. ReplaceSession.Commit 返回 ErrCompensationIncomplete -> 900006 + outcome="unknown"
	_, storeComp, revComp := setupStore(t)
	spyComp := &spyReplaceDocStore{
		DocumentStore: storeComp,
		commitErr:     errors.Join(apperr.ErrDocumentStore, apperr.ErrCompensationIncomplete),
	}
	dbComp, txComp := newUpdateTestDB(t)
	_ = dbComp.Callback().Query().After("gorm:query").Register("test:kcompq", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			*dest = []memory.Memory{{ID: m1, Kind: "knowledge", Status: "active"}}
		case *[]knowledge.Knowledge:
			*dest = []knowledge.Knowledge{{MemoryID: m1, DocumentPath: docRel, DocumentRevision: revComp}}
		}
	})
	_, err = newTestKnowledgeUpdateService(dbComp, spyComp).UpdateOne(
		context.Background(),
		dto.KnowledgeUpdatePlan{ID: m1, MemoryFields: map[string]any{}, DetailFields: map[string]any{}},
		&UploadedKnowledgeFile{Filename: "new.md", Content: strings.NewReader("v2")},
	)
	code, _, details, _ = apperr.Resolve(err, apperr.CodeMemoryNotFound)
	det, ok = details.(*dto.UpdateError)
	if code != apperr.CodeDocumentStoreError || !ok || det.Outcome != "unknown" || txComp.rollbacks != 1 || spyComp.lastSession.rollbacks != 0 {
		t.Fatalf("补偿失败期望 900006 + unknown: code=%d det=%#v tx=%+v", code, det, txComp)
	}

	// 7. 提交前取消导致 sql.ErrTxDone（database/sql 已自动回滚）-> 仍必须触发 ReplaceSession.Rollback 还原文件与 HEAD
	rootDone, storeDone, revDone := setupStore(t)
	spyDone := &spyReplaceDocStore{DocumentStore: storeDone}
	dbDone, txDone := newUpdateTestDB(t)
	txDone.rollbackErr = sql.ErrTxDone
	_ = dbDone.Callback().Query().After("gorm:query").Register("test:kdoneq", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			*dest = []memory.Memory{{ID: m1, Kind: "knowledge", Status: "active"}}
		case *[]knowledge.Knowledge:
			*dest = []knowledge.Knowledge{{MemoryID: m1, DocumentPath: docRel, DocumentRevision: revDone}}
		}
	})
	_ = dbDone.Callback().Update().After("gorm:update").Register("test:kdoneu", func(d *gorm.DB) {
		_ = d.AddError(context.Canceled)
	})
	_, err = newTestKnowledgeUpdateService(dbDone, spyDone).UpdateOne(
		context.Background(),
		dto.KnowledgeUpdatePlan{ID: m1, MemoryFields: map[string]any{}, DetailFields: map[string]any{}},
		&UploadedKnowledgeFile{Filename: "new.md", Content: strings.NewReader("v2-canceled")},
	)
	code, _, details, _ = apperr.Resolve(err, apperr.CodeMemoryNotFound)
	det, ok = details.(*dto.UpdateError)
	if !ok || det.Outcome != "rolled_back" || spyDone.lastSession.rollbacks != 1 {
		t.Fatalf("sql.ErrTxDone 应视为 PG 已回滚并执行 Git 补偿: code=%d det=%#v rollbacks=%d", code, det, spyDone.lastSession.rollbacks)
	}
	restoredDone, _ := os.ReadFile(filepath.Join(rootDone, docRel))
	if string(restoredDone) != "v1" {
		t.Fatalf("sql.ErrTxDone 后文件未还原: %q", restoredDone)
	}
	headDoneOut, _ := exec.Command("git", "-C", rootDone, "rev-parse", "HEAD").Output()
	if strings.TrimSpace(string(headDoneOut)) != revDone {
		t.Fatalf("sql.ErrTxDone 后 HEAD 未还原: got %s want %s", strings.TrimSpace(string(headDoneOut)), revDone)
	}
}
