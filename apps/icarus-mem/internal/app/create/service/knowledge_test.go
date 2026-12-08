package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/docstore"
)

func knowledgeTestService(t *testing.T) (*KnowledgeCreateService, *gorm.DB, *createTestTransaction, string) {
	t.Helper()
	db, tx := createTestDB(t)
	root := t.TempDir()
	store, err := docstore.NewLocalGitStore(docstore.StoreConfig{RootDir: root, MaxFileBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	return NewKnowledgeCreateService(db, memory.NewMemoryService(memory.NewMemoryRepository(nil)), knowledge.NewKnowledgeService(knowledge.NewKnowledgeRepository(nil)), store, new(testGraphWriter), 5000000000, testEmbedder{}), db, tx, root
}

func knowledgeTestRequest() dto.KnowledgeCreateRequest {
	importance, trust := float32(0), float32(1)
	return dto.KnowledgeCreateRequest{Title: "知识标题", Description: "知识摘要", Importance: &importance, SourceTrust: &trust, Source: "conversation", DecayDays: json.RawMessage("null")}
}

func knowledgeGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func knowledgeEmptyStaging(t *testing.T, root string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, ".icarus-mem", "staging"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("暂存文件未清理: %v, %v", entries, err)
	}
}

func TestKnowledgeGraphFailureKeepsCommittedFile(t *testing.T) {
	svc, db, tx, root := knowledgeTestService(t)
	var m memory.Memory
	var k knowledge.Knowledge
	db.Callback().Create().After("gorm:create").Register("test:graph_store", func(d *gorm.DB) {
		switch v := d.Statement.Dest.(type) {
		case *memory.Memory:
			m = *v
		case *knowledge.Knowledge:
			k = *v
		}
	})
	db.Callback().Query().After("gorm:query").Register("test:graph_load", func(d *gorm.DB) {
		switch v := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			*v = []memory.Memory{m}
		case *[]knowledge.Knowledge:
			*v = []knowledge.Knowledge{k}
		}
	})
	svc.graph = &testGraphWriter{err: errors.New("graph unavailable")}
	_, err := svc.CreateKnowledge(context.Background(), knowledgeTestRequest(), "keep.md", strings.NewReader("keep body"))
	code, _, _, _ := apperr.Resolve(err, 100004)
	body, readErr := os.ReadFile(filepath.Join(root, "raw/keep.md"))
	if code != 900005 || tx.commits != 1 || tx.rollbacks != 0 || readErr != nil || string(body) != "keep body" || knowledgeGit(t, root, "show", "HEAD:raw/keep.md") != "keep body" {
		t.Fatalf("图错误不得回退已提交文件: err=%v body=%q read=%v tx=%+v", err, body, readErr, tx)
	}
}

func TestKnowledgeCreateServiceWrites(t *testing.T) {
	for _, documentPath := range []string{"", "icarus-mem/summaries/a.md"} {
		t.Run(documentPath, func(t *testing.T) {
			svc, db, tx, root := knowledgeTestService(t)
			request := knowledgeTestRequest()
			wantPath := "raw/a.md"
			if documentPath != "" {
				request.DocumentPath = &documentPath
				wantPath = documentPath
			}
			writes := 0
			if err := db.Callback().Create().After("gorm:create").Register("test:transaction", func(db *gorm.DB) {
				if db.Statement.ConnPool != tx {
					t.Fatal("主副表没有复用同一个事务")
				}
				if db.Statement.Table == "knowledge" {
					detail := db.Statement.Dest.(*knowledge.Knowledge)
					if detail.DocumentPath != wantPath || detail.DocumentRevision != knowledgeGit(t, root, "rev-parse", "HEAD") || detail.ContentHash != "sha256:ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
						t.Fatalf("副表写入前未回填真实文档信息: %+v", detail)
					}
				}
				writes++
			}); err != nil {
				t.Fatal(err)
			}
			result, err := svc.CreateKnowledge(context.Background(), request, "a.md", strings.NewReader("abc"))
			if err != nil {
				t.Fatal(err)
			}
			if result.Memory.ID.Version() != 7 || result.Knowledge.MemoryID != result.Memory.ID || result.Memory.Kind != "knowledge" || result.Memory.Tier != "long" || result.Memory.CreatedAt.IsZero() || result.Memory.UpdatedAt.IsZero() {
				t.Fatalf("主副表身份、类型策略或时间戳错误: %+v", result)
			}
			if result.Knowledge.DocumentPath != wantPath || result.Knowledge.DocumentRevision != knowledgeGit(t, root, "rev-parse", "HEAD") || result.Knowledge.ContentHash != "sha256:ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
				t.Fatalf("响应未包含真实文档信息: %+v", result)
			}
			data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(wantPath)))
			if err != nil || string(data) != "abc" || knowledgeGit(t, root, "show", "HEAD:"+wantPath) != "abc" || knowledgeGit(t, root, "status", "--porcelain") != "" {
				t.Fatalf("落盘文件或 Git 状态错误: %q, %v", data, err)
			}
			if writes != 2 || tx.begins != 1 || tx.commits != 1 || tx.rollbacks != 0 || svc.MaxFileBytes() != 1024 {
				t.Fatalf("双写、事务生命周期或文件上限错误: writes=%d, tx=%+v", writes, tx)
			}
			knowledgeEmptyStaging(t, root)
		})
	}
}

func TestKnowledgeCreateServicePreflight(t *testing.T) {
	for _, field := range []string{"metadata", "path", "file", "filename"} {
		t.Run(field, func(t *testing.T) {
			svc, _, tx, root := knowledgeTestService(t)
			request, filename := knowledgeTestRequest(), "a.md"
			var file io.Reader = strings.NewReader("abc")
			switch field {
			case "metadata":
				request.Importance = nil
			case "path":
				path := "../a.md"
				request.DocumentPath = &path
			case "file":
				file = nil
			case "filename":
				filename = " "
			}
			result, err := svc.CreateKnowledge(context.Background(), request, filename, file)
			var failure *dto.CreateError
			code, _, details, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
			if result != nil || !errors.As(err, &failure) || failure.Stage != "validate" || failure.Outcome != "not_applied" || tx.begins != 0 || code != 100001 || details != failure {
				t.Fatalf("预检查失败不应开启事务: result=%v, error=%v, tx=%+v", result, err, tx)
			}
			entries, err := os.ReadDir(root)
			if err != nil || len(entries) != 0 {
				t.Fatalf("预检查失败不应触碰磁盘: %v, %v", entries, err)
			}
		})
	}
}

func TestKnowledgeCreateServiceUnavailable(t *testing.T) {
	for _, dependency := range []string{"service", "db", "memory", "knowledge", "docStore"} {
		t.Run(dependency, func(t *testing.T) {
			svc, _, tx, root := knowledgeTestService(t)
			switch dependency {
			case "service":
				svc = nil
			case "db":
				svc.db = nil
			case "memory":
				svc.memory = nil
			case "knowledge":
				svc.knowledge = nil
			case "docStore":
				svc.docStore = nil
			}
			result, err := svc.CreateKnowledge(context.Background(), dto.KnowledgeCreateRequest{}, "a.md", strings.NewReader("abc"))
			var failure *dto.CreateError
			code, _, details, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
			if result != nil || !errors.As(err, &failure) || failure.Stage != "begin" || failure.Outcome != "not_applied" || code != 900002 || tx.begins != 0 || details != failure {
				t.Fatalf("缺少依赖必须优先返回不可用: result=%v, error=%v, code=%d", result, err, code)
			}
			if (svc == nil || svc.docStore == nil) && svc.MaxFileBytes() != 0 {
				t.Fatal("缺少文档存储时文件上限应为 0")
			}
			entries, err := os.ReadDir(root)
			if err != nil || len(entries) != 0 {
				t.Fatalf("缺少依赖不应触碰磁盘: %v, %v", entries, err)
			}
		})
	}
}

type knowledgeBrokenReader struct{}

func (knowledgeBrokenReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestKnowledgeCreateServiceStageFailure(t *testing.T) {
	for _, tc := range []struct {
		name, stage string
		file        io.Reader
		code        int
		cause       error
	}{
		{"oversize", "validate", strings.NewReader(strings.Repeat("a", 1025)), 100001, apperr.ErrDocumentTooLarge},
		{"empty", "validate", strings.NewReader(""), 100001, nil},
		{"read failure", "stage_document", knowledgeBrokenReader{}, 900006, io.ErrUnexpectedEOF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, _, tx, root := knowledgeTestService(t)
			result, err := svc.CreateKnowledge(context.Background(), knowledgeTestRequest(), "a.md", tc.file)
			code, _, details, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
			failure, ok := details.(*dto.CreateError)
			if result != nil || code != tc.code || !ok || failure.Stage != tc.stage || failure.Outcome != "not_applied" || tx.begins != 0 || (tc.cause != nil && !errors.Is(err, tc.cause)) {
				t.Fatalf("暂存失败必须保留业务码与安全详情: result=%v, error=%v, code=%d, details=%+v", result, err, code, details)
			}
			knowledgeEmptyStaging(t, root)
		})
	}
}

func TestKnowledgeCreateServiceDocumentFailure(t *testing.T) {
	for _, conflict := range []bool{true, false} {
		svc, _, tx, root := knowledgeTestService(t)
		request := knowledgeTestRequest()
		path := "icarus-mem/summaries/a.md"
		request.DocumentPath = &path
		wantCode, wantOutcome := 900006, "rolled_back"
		if conflict {
			if err := os.MkdirAll(filepath.Dir(filepath.Join(root, path)), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, path), []byte("existing"), 0600); err != nil {
				t.Fatal(err)
			}
			wantCode, wantOutcome = 100005, "not_applied"
		} else if err := os.WriteFile(filepath.Join(root, ".git"), []byte("invalid git directory"), 0600); err != nil {
			t.Fatal(err)
		}
		result, err := svc.CreateKnowledge(context.Background(), request, "a.md", strings.NewReader("abc"))
		code, _, details, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
		failure, ok := details.(*dto.CreateError)
		if result != nil || code != wantCode || !ok || failure.Stage != "write_document" || failure.Outcome != wantOutcome || tx.begins != 0 {
			t.Fatalf("文档保存失败必须保留业务码与详情且不写 DB: result=%v, error=%v, code=%d, details=%+v", result, err, code, details)
		}
		if conflict {
			data, readErr := os.ReadFile(filepath.Join(root, path))
			if !errors.Is(err, apperr.ErrDocumentConflict) || failure.Issues[0].Path != "document_path" || failure.Issues[0].Reason != "目标文档路径已存在" || failure.Issues[0].Suggestion != "更换 document_path 后重试，避免覆盖已有文档" || readErr != nil || string(data) != "existing" {
				t.Fatalf("冲突必须保留已有文件并定位路径: %v, %+v", err, failure)
			}
		}
		knowledgeEmptyStaging(t, root)
	}
}

func TestKnowledgeCreateServiceIncompleteDocumentCompensation(t *testing.T) {
	for _, failure := range []string{"remove document", "reset index", "rollback commit", "undo initialization"} {
		t.Run(failure, func(t *testing.T) {
			svc, _, tx, root := knowledgeTestService(t)
			hookName, target := "pre-commit", "raw/a.md"
			if failure == "undo initialization" {
				knowledgeGit(t, root, "init")
				target = "index.md"
			} else {
				if _, err := svc.CreateKnowledge(context.Background(), knowledgeTestRequest(), "seed.md", strings.NewReader("seed")); err != nil {
					t.Fatal(err)
				}
				tx.begins, tx.commits, tx.rollbacks = 0, 0, 0
			}
			ending := "exit 1\n"
			if failure == "reset index" {
				target = ".git/index"
			}
			if failure == "rollback commit" {
				hookName, ending = "post-commit", "kill -TERM \"$PPID\"\n"
			}
			hook := "#!/bin/sh\nrm -f " + target + "\nmkdir " + target + "\nprintf obstruction > " + target + "/obstruction\n" + ending
			if err := os.WriteFile(filepath.Join(root, ".git", "hooks", hookName), []byte(hook), 0700); err != nil {
				t.Fatal(err)
			}

			result, err := svc.CreateKnowledge(context.Background(), knowledgeTestRequest(), "a.md", strings.NewReader("abc"))
			code, _, details, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
			createFailure, ok := details.(*dto.CreateError)
			if result != nil || !errors.Is(err, apperr.ErrDocumentStore) || !errors.Is(err, apperr.ErrCompensationIncomplete) || code != 900006 || !ok || createFailure.Stage != "write_document" || createFailure.Outcome != "unknown" || len(createFailure.Issues) == 0 || createFailure.Issues[0].Suggestion == "" || tx.begins != 0 {
				t.Fatalf("文档补偿不完整必须返回未知结果并提示核对: result=%v, error=%v, code=%d, details=%+v, tx=%+v", result, err, code, details, tx)
			}
			if _, err := os.Stat(filepath.Join(root, target, "obstruction")); err != nil {
				t.Fatalf("故障未留下待核对文档: %v", err)
			}
			data, err := json.Marshal(createFailure)
			if err != nil || strings.Contains(string(data), root) || strings.Contains(string(data), "obstruction") {
				t.Fatalf("补偿失败详情泄漏内部信息: %s, %v", data, err)
			}
			knowledgeEmptyStaging(t, root)
		})
	}
}

type knowledgeCancelStore struct {
	docstore.DocumentStore
	cancel context.CancelFunc
}

func (s knowledgeCancelStore) BeginCommit(ctx context.Context, staged *docstore.StagedDocument, path *string) (docstore.CommitSession, error) {
	session, err := s.DocumentStore.BeginCommit(ctx, staged, path)
	if err == nil {
		s.cancel()
	}
	return session, err
}

type knowledgeCancelPool struct{ *createTestPool }

func (p knowledgeCancelPool) BeginTx(ctx context.Context, opts *sql.TxOptions) (gorm.ConnPool, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return p.createTestPool.BeginTx(ctx, opts)
}

func TestKnowledgeCreateServiceCanceledBeforeDatabaseBeginCompensates(t *testing.T) {
	svc, db, tx, root := knowledgeTestService(t)
	seed, err := svc.CreateKnowledge(context.Background(), knowledgeTestRequest(), "seed.md", strings.NewReader("seed"))
	if err != nil {
		t.Fatal(err)
	}
	parent := seed.Knowledge.DocumentRevision
	tx.begins, tx.commits, tx.rollbacks = 0, 0, 0
	db.Statement.ConnPool = knowledgeCancelPool{db.Statement.ConnPool.(*createTestPool)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	svc.docStore = knowledgeCancelStore{DocumentStore: svc.docStore, cancel: cancel}

	result, err := svc.CreateKnowledge(ctx, knowledgeTestRequest(), "a.md", strings.NewReader("abc"))
	var failure *dto.CreateError
	if result != nil || !errors.Is(err, context.Canceled) || !errors.As(err, &failure) || failure.Stage != "begin" || failure.Outcome != "not_applied" || tx.begins != 0 {
		t.Fatalf("取消后 DB 未开始必须成功补偿文档: result=%v, error=%v, details=%+v, tx=%+v", result, err, failure, tx)
	}
	if _, statErr := os.Stat(filepath.Join(root, "raw", "a.md")); !errors.Is(statErr, os.ErrNotExist) || knowledgeGit(t, root, "rev-parse", "HEAD") != parent || knowledgeGit(t, root, "status", "--porcelain") != "" {
		t.Fatalf("取消后补偿必须清理文件与提交: %v", statErr)
	}
	knowledgeEmptyStaging(t, root)
}

func TestKnowledgeCreateServiceDatabaseFailure(t *testing.T) {
	for _, table := range []string{"memory", "knowledge", "commit", "compensation"} {
		t.Run(table, func(t *testing.T) {
			svc, db, tx, root := knowledgeTestService(t)
			seed, err := svc.CreateKnowledge(context.Background(), knowledgeTestRequest(), "seed.md", strings.NewReader("seed"))
			if err != nil {
				t.Fatal(err)
			}
			parent := seed.Knowledge.DocumentRevision
			tx.begins, tx.commits, tx.rollbacks = 0, 0, 0
			storageError := errors.New("private database details")
			lockPath := filepath.Join(root, ".git", "index.lock")
			if table == "commit" {
				tx.commitError = storageError
			} else if err := db.Callback().Create().Before("gorm:create").Register("test:failure", func(db *gorm.DB) {
				if db.Statement.Table == table || table == "compensation" {
					if table == "compensation" {
						if err := os.WriteFile(lockPath, []byte("locked"), 0600); err != nil {
							t.Fatal(err)
						}
					}
					db.AddError(storageError)
				}
			}); err != nil {
				t.Fatal(err)
			}
			request := knowledgeTestRequest()
			path := "icarus-mem/summaries/a.md"
			request.DocumentPath = &path
			result, err := svc.CreateKnowledge(context.Background(), request, "a.md", strings.NewReader("abc"))
			var failure *dto.CreateError
			code, _, details, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
			wantCode := 900004
			if table == "compensation" {
				wantCode = 900006
			}
			if result != nil || !errors.Is(err, storageError) || !errors.As(err, &failure) || tx.begins != 1 || code != wantCode || details != failure {
				t.Fatalf("数据库错误必须保留原因与创建详情: result=%v, error=%v, tx=%+v", result, err, tx)
			}
			switch table {
			case "commit":
				data, readErr := os.ReadFile(filepath.Join(root, path))
				if failure.Stage != "commit" || failure.Outcome != "unknown" || len(failure.IDs) != 1 || failure.IDs[0].Version() != 7 || tx.commits != 1 || readErr != nil || string(data) != "abc" || knowledgeGit(t, root, "rev-parse", "HEAD") == parent || knowledgeGit(t, root, "show", "HEAD:"+path) != "abc" {
					t.Fatalf("提交结果未知必须保留文件与 Git 提交: %+v, %v, tx=%+v", failure, readErr, tx)
				}
			case "compensation":
				if removeErr := os.Remove(lockPath); removeErr != nil {
					t.Fatal(removeErr)
				}
				if failure.Stage != "write_memory" || failure.Outcome != "unknown" || !errors.Is(failure.Cause, apperr.ErrDocumentStore) || len(failure.Issues) < 2 || failure.Issues[len(failure.Issues)-1].Suggestion == "" || tx.rollbacks != 1 || tx.commits != 0 {
					t.Fatalf("跨存储补偿失败必须合并原因并提示核对: %+v, tx=%+v", failure, tx)
				}
				data, marshalErr := json.Marshal(failure)
				if marshalErr != nil || strings.Contains(string(data), "private database details") || strings.Contains(string(data), root) {
					t.Fatalf("补偿提示泄漏内部信息: %s, %v", data, marshalErr)
				}
			default:
				if failure.Stage != "write_"+table || failure.Outcome != "rolled_back" || tx.rollbacks != 1 || tx.commits != 0 {
					t.Fatalf("双写失败必须回滚数据库: %+v, tx=%+v", failure, tx)
				}
				if _, statErr := os.Stat(filepath.Join(root, path)); !errors.Is(statErr, os.ErrNotExist) || knowledgeGit(t, root, "rev-parse", "HEAD") != parent {
					t.Fatalf("双写失败必须撤销文档与 Git 提交: %v", statErr)
				}
			}
			if table != "compensation" && knowledgeGit(t, root, "status", "--porcelain") != "" {
				t.Fatal("成功补偿或未知提交的 Git 工作区必须干净")
			}
			knowledgeEmptyStaging(t, root)
		})
	}
}
