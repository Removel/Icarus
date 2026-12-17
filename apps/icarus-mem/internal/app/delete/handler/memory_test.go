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

func TestMemoryDeleteHandler(t *testing.T) {
	id := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	docRel := "guides/h.md"

	root := t.TempDir()
	store, err := docstore.NewLocalGitStore(docstore.StoreConfig{RootDir: root, MaxFileBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	staged, err := store.Stage(context.Background(), "h.md", strings.NewReader("doc"))
	if err != nil {
		t.Fatal(err)
	}
	defer staged.Cleanup()
	cs, err := store.BeginCommit(context.Background(), staged, &docRel)
	if err != nil {
		t.Fatal(err)
	}
	_ = cs.Close()

	db := newHandlerTestDB(t)
	missingMode := false
	_ = db.Callback().Query().After("gorm:query").Register("test:mhq", func(d *gorm.DB) {
		if missingMode {
			return
		}
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			*dest = []memory.Memory{{ID: id, Kind: "knowledge", Status: "active"}}
		case *[]knowledge.Knowledge:
			*dest = []knowledge.Knowledge{{MemoryID: id, DocumentPath: docRel}}
		}
	})
	_ = db.Callback().Update().After("gorm:update").Register("test:mhu", func(d *gorm.DB) { d.RowsAffected = 1 })
	_ = db.Callback().Delete().After("gorm:delete").Register("test:mhd", func(d *gorm.DB) { d.RowsAffected = 1 })

	router := newHandlerTestRouter(t, db, store)
	batchBody := `{"ids":["` + id.String() + `"]}`

	for _, tc := range []struct {
		path, body string
		wantRev    bool
	}{
		{"/api/app/memories/" + id.String(), "", false},
		{"/api/app/memories/batch", batchBody, false},
		{"/api/app/memories/" + id.String() + "/hard", "", true},
		{"/api/app/memories/batch/hard", batchBody, false},
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("DELETE", tc.path, strings.NewReader(tc.body)))
		var resp struct {
			Code int `json:"code"`
			Data struct {
				DeletedIDs           []uuid.UUID `json:"deleted_ids"`
				CascadedLinkIDs      []uuid.UUID `json:"cascaded_link_ids"`
				BrokenEvolutionLinks []any       `json:"broken_evolution_links"`
				DocumentRevision     string      `json:"document_revision"`
			} `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || w.Code != 200 || resp.Code != 0 ||
			len(resp.Data.DeletedIDs) != 1 || resp.Data.DeletedIDs[0] != id ||
			resp.Data.CascadedLinkIDs == nil || resp.Data.BrokenEvolutionLinks == nil ||
			(tc.wantRev && resp.Data.DocumentRevision == "") {
			t.Fatalf("DELETE %s 失败: HTTP %d %s, err=%v", tc.path, w.Code, w.Body, err)
		}
	}

	for _, tc := range []struct {
		path, body string
		wantCode   int
	}{
		{"/api/app/memories/not-a-uuid", "", 100001},
		{"/api/app/memories/batch", `{"ids":["` + id.String() + `"],"extra":1}`, 100003},
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("DELETE", tc.path, strings.NewReader(tc.body)))
		var resp struct {
			Code int `json:"code"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || w.Code != 200 || resp.Code != tc.wantCode {
			t.Fatalf("%s 期望 %d, got HTTP %d %s", tc.path, tc.wantCode, w.Code, w.Body)
		}
	}

	missingMode = true
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("DELETE", "/api/app/memories/"+id.String(), nil))
	var resp struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || w.Code != 200 || resp.Code != 200001 {
		t.Fatalf("缺失 memory 期望 200001, got HTTP %d %s", w.Code, w.Body)
	}
}
