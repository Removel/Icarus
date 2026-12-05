package handler

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/docstore"
)

func TestReadHandlersBatchGetAndKnowledgeContent(t *testing.T) {
	id := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	docRel := "guides/h.md"
	root := t.TempDir()
	store, err := docstore.NewLocalGitStore(docstore.StoreConfig{RootDir: root, MaxFileBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	staged, err := store.Stage(context.Background(), "h.md", strings.NewReader("wiki-content"))
	if err != nil {
		t.Fatal(err)
	}
	defer staged.Cleanup()
	cs, err := store.BeginCommit(context.Background(), staged, &docRel)
	if err != nil {
		t.Fatal(err)
	}
	savedHash := cs.Saved().ContentHash
	savedRev := cs.Saved().DocumentRevision
	_ = cs.Close()

	db := newReadHandlerTestDB(t)
	_ = db.Callback().Query().After("gorm:query").Register("test:rhq", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			*dest = []memory.Memory{{ID: id, Kind: "knowledge", Status: "archived", Tier: "long"}}
		case *[]knowledge.Knowledge:
			*dest = []knowledge.Knowledge{{MemoryID: id, Title: "标题", DocumentPath: docRel, DocumentRevision: savedRev, ContentHash: savedHash}}
		case *knowledge.Knowledge:
			*dest = knowledge.Knowledge{MemoryID: id, Title: "标题", DocumentPath: docRel, DocumentRevision: savedRev, ContentHash: savedHash}
		}
	})

	router := newReadHandlerTestRouter(t, db, store)

	// 1. batch-get
	wBatch := httptest.NewRecorder()
	router.ServeHTTP(wBatch, httptest.NewRequest("POST", "/api/app/memories/batch-get", strings.NewReader(`{"ids":["`+id.String()+`"],"include_archived":true}`)))
	var resBatch struct {
		Code int `json:"code"`
		Data struct {
			Items []any `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(wBatch.Body.Bytes(), &resBatch); err != nil || wBatch.Code != 200 || resBatch.Code != 0 || len(resBatch.Data.Items) != 1 {
		t.Fatalf("batch-get 失败: HTTP %d %s, err=%v", wBatch.Code, wBatch.Body, err)
	}

	// 2. knowledge/:id/content?include_archived=true
	wDoc := httptest.NewRecorder()
	router.ServeHTTP(wDoc, httptest.NewRequest("GET", "/api/app/knowledge/"+id.String()+"/content?include_archived=true", nil))
	var resDoc struct {
		Code int `json:"code"`
		Data struct {
			Content string `json:"content"`
		} `json:"data"`
	}
	if err := json.Unmarshal(wDoc.Body.Bytes(), &resDoc); err != nil || wDoc.Code != 200 || resDoc.Code != 0 || resDoc.Data.Content != "wiki-content" {
		t.Fatalf("knowledge content 失败: HTTP %d %s, err=%v", wDoc.Code, wDoc.Body, err)
	}

	// 3. include_archived 非法布尔 -> 100001
	wBad := httptest.NewRecorder()
	router.ServeHTTP(wBad, httptest.NewRequest("GET", "/api/app/knowledge/"+id.String()+"/content?include_archived=notbool", nil))
	var resBad struct{ Code int }
	if _ = json.Unmarshal(wBad.Body.Bytes(), &resBad); resBad.Code != 100001 {
		t.Fatalf("非法 include_archived 期望 100001, got %s", wBad.Body)
	}
}
