package handler

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/service"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/docstore"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

const knowledgeMetadata = `{"title":"知识标题","description":"知识摘要","importance":0,"source_trust":1,"source":"conversation","decay_days":null}`

type knowledgePart struct{ name, filename, content string }

func knowledgeUpload(t *testing.T, parts ...knowledgePart) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for _, part := range parts {
		var dst io.Writer
		var err error
		if part.name == "file" {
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
	request := httptest.NewRequest(http.MethodPost, "/api/app/knowledge", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	return request
}

func knowledgeRouter(svc *service.KnowledgeCreateService) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(response.RecoveryMiddleware(), response.ErrorMiddleware())
	NewKnowledgeCreateHandler(svc).RegisterRoutes(router.Group("/api/app"))
	return router
}

func assertKnowledgeFailure(t *testing.T, router http.Handler, request *http.Request, code int, stage, field string) {
	t.Helper()
	writer := httptest.NewRecorder()
	router.ServeHTTP(writer, request)
	var result struct {
		Code  int              `json:"code"`
		Data  any              `json:"data"`
		Error *dto.CreateError `json:"error"`
	}
	if err := json.Unmarshal(writer.Body.Bytes(), &result); err != nil || writer.Code != 200 || result.Code != code || result.Data != nil || result.Error == nil || result.Error.Stage != stage || result.Error.Outcome != "not_applied" {
		t.Fatalf("HTTP %d %s, decode error: %v", writer.Code, writer.Body, err)
	}
	if field != "" && (len(result.Error.Issues) == 0 || result.Error.Issues[0].Path != field || result.Error.Issues[0].ObjectType != "knowledge") {
		t.Fatalf("未定位知识创建字段 %s: %s", field, writer.Body)
	}
}

func TestKnowledgeCreateHandlerDecode(t *testing.T) {
	metadata := knowledgePart{name: "metadata", content: knowledgeMetadata}
	file := knowledgePart{name: "file", filename: "a.md", content: "abc"}
	for _, tc := range []struct {
		name  string
		parts []knowledgePart
		code  int
		field string
	}{
		{"missing both", nil, 100002, "metadata"},
		{"missing file", []knowledgePart{metadata}, 100002, "file"},
		{"missing metadata", []knowledgePart{file}, 100002, "metadata"},
		{"empty filename", []knowledgePart{metadata, {name: "file", content: "abc"}}, 100002, "file"},
		{"empty metadata", []knowledgePart{{name: "metadata"}, file}, 100002, "metadata"},
		{"invalid JSON", []knowledgePart{{name: "metadata", content: "{"}, file}, 100003, "metadata"},
		{"trailing JSON", []knowledgePart{{name: "metadata", content: knowledgeMetadata + " {}"}, file}, 100003, "metadata"},
		{"unknown JSON field", []knowledgePart{{name: "metadata", content: strings.TrimSuffix(knowledgeMetadata, "}") + `,"kind":"event"}`}, file}, 100003, "kind"},
		{"wrong JSON type", []knowledgePart{{name: "metadata", content: `{"importance":"high"}`}, file}, 100003, "importance"},
		{"unknown form field", []knowledgePart{{name: "other", content: "x"}, metadata, file}, 100003, "other"},
		{"duplicate metadata", []knowledgePart{metadata, metadata, file}, 100003, "metadata"},
		{"duplicate file", []knowledgePart{file, file, metadata}, 100003, "file"},
		{"unknown trailing field", []knowledgePart{metadata, file, {name: "other", content: "x"}}, 100003, "other"},
		{"trailing duplicate metadata", []knowledgePart{metadata, file, metadata}, 100003, "metadata"},
		{"trailing duplicate file", []knowledgePart{metadata, file, file}, 100003, "file"},
		{"metadata limit", []knowledgePart{{name: "metadata", content: strings.Repeat(" ", (1<<20)+1)}, file}, 100001, "metadata"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			t.Setenv("TMPDIR", tmp)
			svc, _ := knowledgeHandlerService(t, 2<<20)
			assertKnowledgeFailure(t, knowledgeRouter(svc), knowledgeUpload(t, tc.parts...), tc.code, "decode", tc.field)
			entries, err := os.ReadDir(tmp)
			if err != nil || len(entries) != 0 {
				t.Fatalf("上传临时文件未清理: %v, %v", entries, err)
			}
		})
	}
}

func TestKnowledgeCreateHandlerMultipartErrors(t *testing.T) {
	for _, contentType := range []string{"application/json", "multipart/form-data", "multipart/mixed; boundary=test"} {
		t.Run(contentType, func(t *testing.T) {
			request := httptest.NewRequest("POST", "/api/app/knowledge", strings.NewReader("{}"))
			request.Header.Set("Content-Type", contentType)
			svc, _ := knowledgeHandlerService(t, 1024)
			assertKnowledgeFailure(t, knowledgeRouter(svc), request, 100003, "decode", "")
		})
	}
	request := knowledgeUpload(t, knowledgePart{name: "metadata", content: knowledgeMetadata}, knowledgePart{name: "file", filename: "a.md", content: "abc"})
	body, err := io.ReadAll(request.Body)
	if err != nil {
		t.Fatal(err)
	}
	request.Body = io.NopCloser(bytes.NewReader(body[:len(body)-12]))
	svc, _ := knowledgeHandlerService(t, 1024)
	assertKnowledgeFailure(t, knowledgeRouter(svc), request, 100003, "decode", "")
}

type knowledgeObservedBody struct {
	io.ReadCloser
	reads int
}

func (b *knowledgeObservedBody) Read(p []byte) (int, error) {
	b.reads++
	return b.ReadCloser.Read(p)
}

func TestKnowledgeCreateHandlerUnavailable(t *testing.T) {
	db := &gorm.DB{}
	mem := memory.NewMemoryService(memory.NewMemoryRepository(nil))
	know := knowledge.NewKnowledgeService(knowledge.NewKnowledgeRepository(nil))
	store := &docstore.LocalGitStore{}
	for _, svc := range []*service.KnowledgeCreateService{
		nil,
		service.NewKnowledgeCreateService(nil, mem, know, store, new(testGraphWriter), 5000000000, testEmbedder{}),
		service.NewKnowledgeCreateService(db, nil, know, store, new(testGraphWriter), 5000000000, testEmbedder{}),
		service.NewKnowledgeCreateService(db, mem, nil, store, new(testGraphWriter), 5000000000, testEmbedder{}),
		service.NewKnowledgeCreateService(db, mem, know, nil, new(testGraphWriter), 5000000000, testEmbedder{}),
	} {
		for _, fileFirst := range []bool{false, true} {
			tmp := filepath.Join(t.TempDir(), "unavailable-tmp")
			t.Setenv("TMPDIR", tmp)
			parts := []knowledgePart{{name: "metadata", content: knowledgeMetadata}, {name: "file", filename: "a.md", content: "abc"}}
			if fileFirst {
				parts[0], parts[1] = parts[1], parts[0]
			}
			request := knowledgeUpload(t, parts...)
			body := &knowledgeObservedBody{ReadCloser: request.Body}
			request.Body = body
			assertKnowledgeFailure(t, knowledgeRouter(svc), request, 900002, "begin", "")
			if body.reads != 0 {
				t.Fatalf("不可用服务不得读取上传内容: reads=%d", body.reads)
			}
			if _, err := os.Stat(tmp); !os.IsNotExist(err) {
				t.Fatalf("不可用服务不得创建上传临时目录: %v", err)
			}
		}
	}
}

type knowledgeLimitStore struct {
	docstore.DocumentStore
	limit int64
}

func (s knowledgeLimitStore) MaxFileBytes() int64 { return s.limit }

func TestKnowledgeCreateHandlerRejectsUnboundedStore(t *testing.T) {
	for _, limit := range []int64{0, -1} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "unused"))
			svc := service.NewKnowledgeCreateService(&gorm.DB{}, memory.NewMemoryService(memory.NewMemoryRepository(nil)), knowledge.NewKnowledgeService(knowledge.NewKnowledgeRepository(nil)), knowledgeLimitStore{limit: limit}, new(testGraphWriter), 5000000000, testEmbedder{})
			request := knowledgeUpload(t, knowledgePart{name: "file", filename: "a.md", content: "abc"})
			body := &knowledgeObservedBody{ReadCloser: request.Body}
			request.Body = body
			assertKnowledgeFailure(t, knowledgeRouter(svc), request, 900006, "decode", "file")
			if body.reads != 0 {
				t.Fatalf("缺少大小限制时不得读取上传内容: reads=%d", body.reads)
			}
		})
	}
}

// 保留真实 GORM SQL 构建与文档存储，仅替代外部数据库事务连接。
type knowledgeHandlerPool struct{ gorm.ConnPool }

func (p *knowledgeHandlerPool) BeginTx(context.Context, *sql.TxOptions) (gorm.ConnPool, error) {
	return &knowledgeHandlerTx{ConnPool: p.ConnPool}, nil
}

type knowledgeHandlerTx struct{ gorm.ConnPool }

func (*knowledgeHandlerTx) Commit() error   { return nil }
func (*knowledgeHandlerTx) Rollback() error { return nil }

func knowledgeHandlerService(t *testing.T, limit int64) (*service.KnowledgeCreateService, string) {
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
	return service.NewKnowledgeCreateService(db, memory.NewMemoryService(memory.NewMemoryRepository(nil)), knowledge.NewKnowledgeService(knowledge.NewKnowledgeRepository(nil)), store, new(testGraphWriter), 5000000000, testEmbedder{}), root
}

func TestKnowledgeCreateHandlerWritesBothPartOrders(t *testing.T) {
	for _, fileFirst := range []bool{false, true} {
		t.Run(map[bool]string{false: "metadata first", true: "file first"}[fileFirst], func(t *testing.T) {
			svc, root := knowledgeHandlerService(t, 3)
			tmp := t.TempDir()
			t.Setenv("TMPDIR", tmp)
			parts := []knowledgePart{{name: "metadata", content: knowledgeMetadata}, {name: "file", filename: "a.md", content: "abc"}}
			if fileFirst {
				parts[0], parts[1] = parts[1], parts[0]
			}
			writer := httptest.NewRecorder()
			knowledgeRouter(svc).ServeHTTP(writer, knowledgeUpload(t, parts...))
			var result struct {
				Code int                         `json:"code"`
				Data dto.KnowledgeCreateResponse `json:"data"`
			}
			if err := json.Unmarshal(writer.Body.Bytes(), &result); err != nil || writer.Code != 200 || result.Code != 0 || result.Data.Memory.Kind != "knowledge" || result.Data.Memory.ID != result.Data.Knowledge.MemoryID || result.Data.Knowledge.DocumentRevision == "" || result.Data.Knowledge.ContentHash != "sha256:ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
				t.Fatalf("创建失败或响应不完整: HTTP %d %s, %v", writer.Code, writer.Body, err)
			}
			data, err := os.ReadFile(filepath.Join(root, "raw", "a.md"))
			if err != nil || string(data) != "abc" {
				t.Fatalf("文件内容未完整传递: %q, %v", data, err)
			}
			entries, err := os.ReadDir(tmp)
			if err != nil || len(entries) != 0 {
				t.Fatalf("上传临时文件未清理: %v, %v", entries, err)
			}
		})
	}
}

func TestKnowledgeCreateHandlerRejectsBeforeApplying(t *testing.T) {
	for _, tc := range []struct {
		name, field string
		parts       []knowledgePart
		code        int
	}{
		{"trailing unknown", "other", []knowledgePart{{name: "metadata", content: knowledgeMetadata}, {name: "file", filename: "a.md", content: "abc"}, {name: "other", content: "x"}}, 100003},
		{"trailing duplicate", "file", []knowledgePart{{name: "metadata", content: knowledgeMetadata}, {name: "file", filename: "a.md", content: "abc"}, {name: "file", filename: "b.md", content: "abc"}}, 100003},
		{"oversize file first", "file", []knowledgePart{{name: "file", filename: "a.md", content: "abcd"}, {name: "metadata", content: knowledgeMetadata}}, 100001},
		{"oversize metadata first", "file", []knowledgePart{{name: "metadata", content: knowledgeMetadata}, {name: "file", filename: "a.md", content: "abcd"}}, 100001},
		{"total body limit", "metadata", []knowledgePart{{name: "metadata", content: strings.Repeat(" ", (1<<20)+1)}, {name: "file", filename: "a.md", content: "abc"}}, 100001},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, root := knowledgeHandlerService(t, 3)
			tmp := t.TempDir()
			t.Setenv("TMPDIR", tmp)
			assertKnowledgeFailure(t, knowledgeRouter(svc), knowledgeUpload(t, tc.parts...), tc.code, "decode", tc.field)
			for _, dir := range []string{root, tmp} {
				entries, err := os.ReadDir(dir)
				if err != nil || len(entries) != 0 {
					t.Fatalf("拒绝请求不得保存文档或泄漏暂存文件: %s: %v, %v", dir, entries, err)
				}
			}
		})
	}
}

type knowledgeFailedWriter struct{ err error }

func (w knowledgeFailedWriter) Write([]byte) (int, error) { return 0, w.err }

func TestKnowledgeCreateHandlerUploadCopyErrors(t *testing.T) {
	writeError := errors.New("private temporary file write failure")
	for _, tc := range []struct {
		name  string
		dst   io.Writer
		src   io.Reader
		code  int
		cause error
	}{
		{"destination failure", knowledgeFailedWriter{writeError}, strings.NewReader("abc"), 900006, apperr.ErrDocumentStore},
		{"malformed stream", io.Discard, io.MultiReader(strings.NewReader("a"), knowledgeErrorReader{io.ErrUnexpectedEOF}), 100003, io.ErrUnexpectedEOF},
		{"body limit", io.Discard, knowledgeErrorReader{&http.MaxBytesError{Limit: 3}}, 100001, apperr.ErrDocumentTooLarge},
		{"file limit", io.Discard, strings.NewReader("abcd"), 100001, apperr.ErrDocumentTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := copyKnowledgeUpload(tc.dst, tc.src, 3)
			code, _, details, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
			failure, ok := details.(*dto.CreateError)
			if code != tc.code || !errors.Is(err, tc.cause) || !ok || failure.Stage != "decode" || failure.Outcome != "not_applied" || failure.Issues[0].Path != "file" {
				t.Fatalf("上传读写错误分类错误: error=%v, code=%d, details=%+v", err, code, details)
			}
			if tc.name == "destination failure" && !errors.Is(err, writeError) {
				t.Fatal("必须保留目标文件写入错误")
			}
		})
	}
}

type knowledgeErrorReader struct{ err error }

func (r knowledgeErrorReader) Read([]byte) (int, error) { return 0, r.err }

func TestKnowledgeCreateHandlerPreservesServiceErrors(t *testing.T) {
	svc, _ := knowledgeHandlerService(t, 3)
	assertKnowledgeFailure(t, knowledgeRouter(svc), knowledgeUpload(t,
		knowledgePart{name: "metadata", content: strings.Replace(knowledgeMetadata, `"title":"知识标题"`, `"title":" "`, 1)},
		knowledgePart{name: "file", filename: "a.md", content: "abc"},
	), 100001, "validate", "title")
	assertKnowledgeFailure(t, knowledgeRouter(svc), knowledgeUpload(t,
		knowledgePart{name: "metadata", content: knowledgeMetadata}, knowledgePart{name: "file", filename: "a.md"},
	), 100001, "validate", "file")
}
