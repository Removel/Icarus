package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/docstore"
)

func TestKnowledgeUpdateHandlerJSONAndMultipart(t *testing.T) {
	id := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	docRel := "guides/h.md"

	root := t.TempDir()
	store, err := docstore.NewLocalGitStore(docstore.StoreConfig{RootDir: root, MaxFileBytes: 32})
	if err != nil {
		t.Fatal(err)
	}
	staged, err := store.Stage(context.Background(), "h.md", strings.NewReader("v1"))
	if err != nil {
		t.Fatal(err)
	}
	defer staged.Cleanup()
	cs, err := store.BeginCommit(context.Background(), staged, &docRel)
	if err != nil {
		t.Fatal(err)
	}
	rev := cs.Saved().DocumentRevision
	_ = cs.Close()

	db := newHandlerTestDB(t)
	_ = db.Callback().Query().After("gorm:query").Register("test:khq", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			*dest = []memory.Memory{{ID: id, Kind: "knowledge", Status: "active"}}
		case *[]knowledge.Knowledge:
			*dest = []knowledge.Knowledge{{MemoryID: id, Title: "标题", DocumentPath: docRel, DocumentRevision: rev}}
		}
	})
	_ = db.Callback().Update().After("gorm:update").Register("test:khu", func(d *gorm.DB) {
		d.RowsAffected = 1
		if d.Statement.Table == "knowledge" {
			if m, ok := d.Statement.Dest.(map[string]any); ok {
				if r, ok := m["document_revision"].(string); ok {
					rev = r
				}
			}
		}
	})

	router := newHandlerTestRouter(t, db, store)

	// 1. 单条 application/json 与批量 /batch
	for _, tc := range []struct {
		path, body string
	}{
		{"/api/app/knowledge/" + id.String(), `{"title":"新标题"}`},
		{"/api/app/knowledge/batch", `{"items":[{"id":"` + id.String() + `","title":"新标题"}]}`},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("PATCH", tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, req)
		var resp struct {
			Code int `json:"code"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || w.Code != 200 || resp.Code != 0 {
			t.Fatalf("PATCH %s 失败: HTTP %d %s, err=%v", tc.path, w.Code, w.Body, err)
		}
	}

	// 2. multipart 仅传 file 替换正文（不传 metadata）-> 成功刷新 revision
	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	part, err := form.CreateFormFile("file", "new.md")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte("v2-body"))
	_ = form.Close()

	oldRev := rev
	wFile := httptest.NewRecorder()
	reqFile := httptest.NewRequest("PATCH", "/api/app/knowledge/"+id.String(), bytes.NewReader(buf.Bytes()))
	reqFile.Header.Set("Content-Type", form.FormDataContentType())
	router.ServeHTTP(wFile, reqFile)
	var respFile struct {
		Code int `json:"code"`
		Data struct {
			Knowledge struct {
				DocumentRevision string `json:"document_revision"`
			} `json:"knowledge"`
		} `json:"data"`
	}
	if err := json.Unmarshal(wFile.Body.Bytes(), &respFile); err != nil || wFile.Code != 200 || respFile.Code != 0 ||
		respFile.Data.Knowledge.DocumentRevision == "" || respFile.Data.Knowledge.DocumentRevision == oldRev {
		t.Fatalf("multipart 仅传 file 更新失败: HTTP %d %s, err=%v", wFile.Code, wFile.Body, err)
	}

	// 3. multipart 超大小限制 -> 100001
	var bigBuf bytes.Buffer
	bigForm := multipart.NewWriter(&bigBuf)
	bigPart, _ := bigForm.CreateFormFile("file", "big.md")
	_, _ = bigPart.Write([]byte(strings.Repeat("a", 64)))
	_ = bigForm.Close()
	wBig := httptest.NewRecorder()
	reqBig := httptest.NewRequest("PATCH", "/api/app/knowledge/"+id.String(), bytes.NewReader(bigBuf.Bytes()))
	reqBig.Header.Set("Content-Type", bigForm.FormDataContentType())
	router.ServeHTTP(wBig, reqBig)
	var resBig struct{ Code int }
	if _ = json.Unmarshal(wBig.Body.Bytes(), &resBig); resBig.Code != 100001 {
		t.Fatalf("超限文件期望 100001, got %s", wBig.Body)
	}

	// 4. multipart 未知表单字段 -> 100003
	var extraBuf bytes.Buffer
	extraForm := multipart.NewWriter(&extraBuf)
	_ = extraForm.WriteField("extra", "bad")
	_ = extraForm.Close()
	wExtra := httptest.NewRecorder()
	reqExtra := httptest.NewRequest("PATCH", "/api/app/knowledge/"+id.String(), bytes.NewReader(extraBuf.Bytes()))
	reqExtra.Header.Set("Content-Type", extraForm.FormDataContentType())
	router.ServeHTTP(wExtra, reqExtra)
	var resExtra struct{ Code int }
	if _ = json.Unmarshal(wExtra.Body.Bytes(), &resExtra); resExtra.Code != 100003 {
		t.Fatalf("未知表单字段期望 100003, got %s", wExtra.Body)
	}
}
