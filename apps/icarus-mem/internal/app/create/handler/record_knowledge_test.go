package handler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/service"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/docstore"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

func recordKnowledgeUpload(t *testing.T, parts ...knowledgePart) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for _, part := range parts {
		var dst io.Writer
		var err error
		if part.name != "metadata" && part.filename != "" || (part.name != "metadata" && part.content != "" && part.name != "other") {
			dst, err = writer.CreateFormFile(part.name, part.filename)
		} else {
			dst, err = writer.CreateFormField(part.name)
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(dst, part.content); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/app/records/knowledge", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	return req
}

func recordKnowledgeRouter(svc *service.RecordKnowledgeService) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(response.RecoveryMiddleware(), response.ErrorMiddleware())
	NewRecordKnowledgeHandler(svc).RegisterRoutes(router.Group("/api/app"))
	return router
}

func recordKnowledgeHandlerService(t *testing.T, limit int64) (*service.RecordKnowledgeService, *gorm.DB, string) {
	t.Helper()
	db, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=unused"), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	db.Statement.ConnPool = &knowledgeHandlerPool{ConnPool: db.Statement.ConnPool}
	root := t.TempDir()
	store, err := docstore.NewLocalGitStore(docstore.StoreConfig{RootDir: root, MaxFileBytes: limit})
	if err != nil {
		t.Fatal(err)
	}
	svc := service.NewRecordKnowledgeService(
		db,
		memory.NewMemoryService(memory.NewMemoryRepository(nil)),
		channel.NewChannelService(channel.NewChannelRepository(nil)),
		knowledge.NewKnowledgeService(knowledge.NewKnowledgeRepository(nil)),
		link.NewLinkService(link.NewLinkRepository(nil)),
		store,
		new(testGraphWriter), 5000000000, testEmbedder{})
	return svc, db, root
}

func TestRecordKnowledgeHandlerDecodeAndCleanup(t *testing.T) {
	validMeta := `{"channel_id":"019b6fc0-0000-7000-8000-000000000001","source_ref":"c","items":[{"ref":"k1","file_field":"f0","title":"t","description":"d","importance":0.8,"source_trust":0.7,"source":"s"}]}`
	metaPart := knowledgePart{name: "metadata", content: validMeta}
	filePart := knowledgePart{name: "f0", filename: "a.md", content: "abc"}

	manyFiles := []knowledgePart{metaPart}
	for i := 0; i < 21; i++ {
		manyFiles = append(manyFiles, knowledgePart{name: fmt.Sprintf("f%d", i), filename: "a.md", content: "x"})
	}

	for _, tc := range []struct {
		name     string
		parts    []knowledgePart
		wantCode int
		wantPath string
	}{
		{"missing metadata", []knowledgePart{filePart}, 100002, "metadata"},
		{"duplicate metadata", []knowledgePart{metaPart, metaPart, filePart}, 100003, "metadata"},
		{"duplicate file field", []knowledgePart{metaPart, filePart, filePart}, 100003, "f0"},
		{"empty filename", []knowledgePart{metaPart, {name: "f0", filename: "", content: "abc"}}, 100002, "f0"},
		{"metadata over 1 MiB", []knowledgePart{{name: "metadata", content: strings.Repeat(" ", (1<<20)+1)}, filePart}, 100001, "metadata"},
		{"over 20 files", manyFiles, 100001, ""},
		{"single file oversize", []knowledgePart{metaPart, {name: "f0", filename: "a.md", content: strings.Repeat("x", 2048)}}, 100001, "f0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			t.Setenv("TMPDIR", tmp)
			svc, _, _ := recordKnowledgeHandlerService(t, 1024)
			writer := httptest.NewRecorder()
			recordKnowledgeRouter(svc).ServeHTTP(writer, recordKnowledgeUpload(t, tc.parts...))
			var result struct {
				Code  int              `json:"code"`
				Data  any              `json:"data"`
				Error *dto.CreateError `json:"error"`
			}
			if err := json.Unmarshal(writer.Body.Bytes(), &result); err != nil || writer.Code != 200 || result.Code != tc.wantCode || result.Data != nil || result.Error == nil {
				t.Fatalf("HTTP %d %s, err=%v", writer.Code, writer.Body, err)
			}
			if tc.wantPath != "" && (len(result.Error.Issues) == 0 || result.Error.Issues[0].Path != tc.wantPath) {
				t.Fatalf("issues = %+v, want path %s", result.Error.Issues, tc.wantPath)
			}
			entries, err := os.ReadDir(tmp)
			if err != nil || len(entries) != 0 {
				t.Fatalf("temp upload files leaked: %v, %v", entries, err)
			}
		})
	}
}

func TestRecordKnowledgeHandlerMultiFileSuccessAllOrders(t *testing.T) {
	chID := uuid.MustParse("019b6fc0-0000-7000-8000-000000000001")
	metaJSON := fmt.Sprintf(`{
		"channel_id":%q,
		"source_ref":"conv-42",
		"items":[
			{"ref":"k1","file_field":"f0","title":"文档1","description":"摘要1","importance":0.8,"source_trust":0.7,"source":"model_inference"},
			{"ref":"k2","file_field":"f1","title":"文档2","description":"摘要2","importance":0.8,"source_trust":0.7,"source":"model_inference"}
		],
		"links":[
			{"from":{"ref":"k2"},"to":{"ref":"k1"},"category":"related","description":"配套","source":"model_inference"}
		]
	}`, chID)

	for _, tc := range []struct {
		name  string
		parts []knowledgePart
	}{
		{"metadata first", []knowledgePart{
			{name: "metadata", content: metaJSON},
			{name: "f0", filename: "a.md", content: "aaa"},
			{name: "f1", filename: "b.md", content: "bbb"},
		}},
		{"metadata middle", []knowledgePart{
			{name: "f0", filename: "a.md", content: "aaa"},
			{name: "metadata", content: metaJSON},
			{name: "f1", filename: "b.md", content: "bbb"},
		}},
		{"metadata last", []knowledgePart{
			{name: "f1", filename: "b.md", content: "bbb"},
			{name: "f0", filename: "a.md", content: "aaa"},
			{name: "metadata", content: metaJSON},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			t.Setenv("TMPDIR", tmp)
			svc, db, _ := recordKnowledgeHandlerService(t, 1024)
			_ = db.Callback().Query().After("gorm:query").Register("test:rk_h_ch", func(db *gorm.DB) {
				if dest, ok := db.Statement.Dest.(*[]channel.Channel); ok {
					*dest = []channel.Channel{{ID: chID, Status: "active"}}
				}
			})
			writer := httptest.NewRecorder()
			recordKnowledgeRouter(svc).ServeHTTP(writer, recordKnowledgeUpload(t, tc.parts...))
			var result struct {
				Code int                          `json:"code"`
				Data *dto.RecordKnowledgeResponse `json:"data"`
			}
			if err := json.Unmarshal(writer.Body.Bytes(), &result); err != nil || writer.Code != 200 || result.Code != 0 || result.Data == nil {
				t.Fatalf("HTTP %d %s, err=%v", writer.Code, writer.Body, err)
			}
			if len(result.Data.Items) != 2 || len(result.Data.Links) != 1 || len(result.Data.Memberships) != 2 {
				t.Fatalf("data = %+v", result.Data)
			}
			entries, err := os.ReadDir(tmp)
			if err != nil || len(entries) != 0 {
				t.Fatalf("temp upload files leaked: %v, %v", entries, err)
			}
		})
	}
}
