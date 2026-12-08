package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/docstore"
)

func recordKnowledgeTestService(t *testing.T) (*RecordKnowledgeService, *gorm.DB, *createTestTransaction, string) {
	t.Helper()
	db, tx := createTestDB(t)
	root := t.TempDir()
	store, err := docstore.NewLocalGitStore(docstore.StoreConfig{RootDir: root, MaxFileBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	svc := NewRecordKnowledgeService(
		db,
		memory.NewMemoryService(memory.NewMemoryRepository(nil)),
		channel.NewChannelService(channel.NewChannelRepository(nil)),
		knowledge.NewKnowledgeService(knowledge.NewKnowledgeRepository(nil)),
		link.NewLinkService(link.NewLinkRepository(nil)),
		store,
		new(testGraphWriter), 5000000000, testEmbedder{})
	return svc, db, tx, root
}

func TestRecordKnowledgeServiceMultiFileWrites(t *testing.T) {
	chID := uuid.MustParse("019b6fc0-0000-7000-8000-000000000001")
	existingMemID := uuid.MustParse("019b6fc0-0000-7000-8000-000000000012")
	svc, db, tx, root := recordKnowledgeTestService(t)

	_ = db.Callback().Query().After("gorm:query").Register("test:rk_q", func(db *gorm.DB) {
		switch dest := db.Statement.Dest.(type) {
		case *[]memory.Memory:
			*dest = []memory.Memory{{ID: existingMemID, Kind: "rule", Status: "active"}}
		case *[]channel.Channel:
			*dest = []channel.Channel{{ID: chID, Status: "active"}}
		}
	})

	body := fmt.Sprintf(`{
		"channel_id":"%s",
		"source_ref":"conv-42",
		"items":[
			{"ref":"k1","file_field":"f0","title":"指南1","description":"说明1","importance":0.8,"source_trust":0.7,"source":"model_inference"},
			{"ref":"k2","file_field":"f1","title":"指南2","description":"说明2","importance":0.8,"source_trust":0.7,"source":"model_inference"},
			{"ref":"k3","file_field":"f2","title":"清单","description":"步骤","importance":0.8,"source_trust":0.7,"source":"model_inference","document_path":"guides/check.md"}
		],
		"links":[
			{"from":{"ref":"k2"},"to":{"ref":"k1"},"category":"related","description":"互连","source":"model_inference"},
			{"from":{"ref":"k1"},"to":{"memory_id":"%s"},"category":"related","description":"关联已有","source":"model_inference"}
		]
	}`, chID, existingMemID)
	req, err := dto.DecodeRecordKnowledgeRequest([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]UploadedKnowledgeFile{
		"f0": {FieldName: "f0", Filename: "note.md", Content: strings.NewReader("one")},
		"f1": {FieldName: "f1", Filename: "note.md", Content: strings.NewReader("two")},
		"f2": {FieldName: "f2", Filename: "check.md", Content: strings.NewReader("three")},
	}
	res, err := svc.CreateKnowledgeRecords(context.Background(), *req, files)
	if err != nil {
		t.Fatalf("CreateKnowledgeRecords failed: %+v", err)
	}
	if len(res.Items) != 3 || len(res.Links) != 2 || len(res.Memberships) != 3 || tx.begins != 1 || tx.commits != 1 {
		t.Fatalf("res=%+v, tx=%+v", res, tx)
	}
	head := knowledgeGit(t, root, "rev-parse", "HEAD")
	wantPaths := []string{"raw/note.md", "raw/note-1.md", "guides/check.md"}
	for i, item := range res.Items {
		if item.MemoryID.Version() != 7 || item.Knowledge.DocumentPath != wantPaths[i] || item.Knowledge.DocumentRevision != head || item.Knowledge.ContentHash == "" {
			t.Fatalf("item[%d] = %+v", i, item)
		}
	}
	if status := knowledgeGit(t, root, "status", "--porcelain"); status != "" {
		t.Fatalf("dirty git worktree: %s", status)
	}
	knowledgeEmptyStaging(t, root)
}

func TestRecordKnowledgeServiceFileMatchingAndConflictErrors(t *testing.T) {
	chID := uuid.MustParse("019b6fc0-0000-7000-8000-000000000001")
	svc, _, tx, root := recordKnowledgeTestService(t)

	req := dto.RecordKnowledgeRequest{
		ChannelID: chID.String(),
		SourceRef: "conv",
		Items:     json.RawMessage(`[{"ref":"k1","file_field":"f0","title":"t","description":"d","importance":0.8,"source_trust":0.7,"source":"s"}]`),
	}

	// Missing declared file
	_, err := svc.CreateKnowledgeRecords(context.Background(), req, map[string]UploadedKnowledgeFile{})
	code, _, details, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
	if code != apperr.CodeMissingArgument || details.(*dto.CreateError).Issues[0].Path != "f0" || tx.begins != 0 {
		t.Fatalf("missing file: code=%d, details=%+v", code, details)
	}

	// Extra undeclared file
	_, err = svc.CreateKnowledgeRecords(context.Background(), req, map[string]UploadedKnowledgeFile{
		"f0":    {FieldName: "f0", Filename: "a.md", Content: strings.NewReader("abc")},
		"extra": {FieldName: "extra", Filename: "b.md", Content: strings.NewReader("xyz")},
	})
	code, _, details, _ = apperr.Resolve(err, apperr.CodeResourceNotFound)
	if code != apperr.CodeInvalidRequestBody || details.(*dto.CreateError).Issues[0].Path != "extra" {
		t.Fatalf("extra file: code=%d, details=%+v", code, details)
	}

	// Empty file rejected
	_, err = svc.CreateKnowledgeRecords(context.Background(), req, map[string]UploadedKnowledgeFile{
		"f0": {FieldName: "f0", Filename: "a.md", Content: strings.NewReader("")},
	})
	code, _, _, _ = apperr.Resolve(err, apperr.CodeResourceNotFound)
	if code != apperr.CodeInvalidArgument {
		t.Fatalf("empty file code = %d, want 100001", code)
	}
	knowledgeEmptyStaging(t, root)
}

func TestRecordKnowledgeServiceRollbackAndUnknownPreservesFiles(t *testing.T) {
	chID := uuid.MustParse("019b6fc0-0000-7000-8000-000000000001")

	t.Run("missing channel rolls back git commit and files", func(t *testing.T) {
		svc, _, tx, root := recordKnowledgeTestService(t)
		p := "guides/rollback.md"
		req := dto.RecordKnowledgeRequest{
			ChannelID: chID.String(),
			SourceRef: "conv",
			Items:     json.RawMessage(fmt.Sprintf(`[{"ref":"k1","file_field":"f0","title":"t","description":"d","importance":0.8,"source_trust":0.7,"source":"s","document_path":%q}]`, p)),
		}
		_, err := svc.CreateKnowledgeRecords(context.Background(), req, map[string]UploadedKnowledgeFile{
			"f0": {FieldName: "f0", Filename: "rollback.md", Content: strings.NewReader("abc")},
		})
		code, _, details, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
		failure := details.(*dto.CreateError)
		if code != apperr.CodeResourceNotFound || failure.Outcome != "rolled_back" || tx.rollbacks != 1 {
			t.Fatalf("code=%d, details=%+v, tx=%+v", code, failure, tx)
		}
		if _, statErr := os.Stat(filepath.Join(root, "guides", "rollback.md")); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("rolled back file still exists: %v", statErr)
		}
		knowledgeEmptyStaging(t, root)
	})

	t.Run("commit unknown keeps files and git commit", func(t *testing.T) {
		svc, db, tx, root := recordKnowledgeTestService(t)
		tx.commitError = errors.New("db commit timeout")
		_ = db.Callback().Query().After("gorm:query").Register("test:rk_commit_unknown", func(db *gorm.DB) {
			if dest, ok := db.Statement.Dest.(*[]channel.Channel); ok {
				*dest = []channel.Channel{{ID: chID, Status: "active"}}
			}
		})
		p := "guides/keep.md"
		req := dto.RecordKnowledgeRequest{
			ChannelID: chID.String(),
			SourceRef: "conv",
			Items:     json.RawMessage(fmt.Sprintf(`[{"ref":"k1","file_field":"f0","title":"t","description":"d","importance":0.8,"source_trust":0.7,"source":"s","document_path":%q}]`, p)),
		}
		_, err := svc.CreateKnowledgeRecords(context.Background(), req, map[string]UploadedKnowledgeFile{
			"f0": {FieldName: "f0", Filename: "keep.md", Content: strings.NewReader("abc")},
		})
		code, _, details, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
		failure := details.(*dto.CreateError)
		if code != apperr.CodeDatabaseError || failure.Outcome != "unknown" || len(failure.IDs) == 0 {
			t.Fatalf("code=%d, details=%+v", code, failure)
		}
		if _, statErr := os.Stat(filepath.Join(root, "guides", "keep.md")); statErr != nil {
			t.Fatalf("unknown commit must preserve file: %v", statErr)
		}
	})
}

type failingBatchCommitStore struct {
	docstore.DocumentStore
	rollbackErr error
}

func (s failingBatchCommitStore) BeginCommitBatch(ctx context.Context, items []docstore.BatchCommitItem) (docstore.BatchCommitSession, error) {
	sess, err := s.DocumentStore.BeginCommitBatch(ctx, items)
	if err != nil {
		return nil, err
	}
	return failingBatchSession{BatchCommitSession: sess, rollbackErr: s.rollbackErr}, nil
}

type failingBatchSession struct {
	docstore.BatchCommitSession
	rollbackErr error
}

func (s failingBatchSession) Rollback(context.Context) error { return s.rollbackErr }

func TestRecordKnowledgeServiceDocCompensationFailureOverridesCode(t *testing.T) {
	chID := uuid.MustParse("019b6fc0-0000-7000-8000-000000000001")
	svc, _, tx, _ := recordKnowledgeTestService(t)
	svc.docStore = failingBatchCommitStore{
		DocumentStore: svc.docStore,
		rollbackErr:   errors.Join(apperr.ErrDocumentStore, errors.New("doc rollback boom")),
	}
	p := "guides/comp-fail.md"
	req := dto.RecordKnowledgeRequest{
		ChannelID: chID.String(),
		SourceRef: "conv",
		Items:     json.RawMessage(fmt.Sprintf(`[{"ref":"k1","file_field":"f0","title":"t","description":"d","importance":0.8,"source_trust":0.7,"source":"s","document_path":%q}]`, p)),
	}
	_, err := svc.CreateKnowledgeRecords(context.Background(), req, map[string]UploadedKnowledgeFile{
		"f0": {FieldName: "f0", Filename: "comp-fail.md", Content: strings.NewReader("abc")},
	})
	code, _, details, internal := apperr.Resolve(err, apperr.CodeResourceNotFound)
	failure, ok := details.(*dto.CreateError)
	if code != apperr.CodeDocumentStoreError || !internal || !ok || failure.Outcome != "unknown" || tx.rollbacks != 1 {
		t.Fatalf("code=%d, internal=%v, details=%+v, tx=%+v, err=%v", code, internal, failure, tx, err)
	}
	if len(failure.Issues) < 2 {
		t.Fatalf("expected original validation issue + compensation issue, got %+v", failure.Issues)
	}
}

func TestRecordKnowledgeServiceDocCompensationAfterMemoryInsertIncludesIDs(t *testing.T) {
	chID := uuid.MustParse("019b6fc0-0000-7000-8000-000000000001")
	svc, db, tx, _ := recordKnowledgeTestService(t)
	svc.docStore = failingBatchCommitStore{
		DocumentStore: svc.docStore,
		rollbackErr:   errors.Join(apperr.ErrDocumentStore, errors.New("doc rollback boom")),
	}
	_ = db.Callback().Query().After("gorm:query").Register("test:rk_comp_ids_q", func(db *gorm.DB) {
		if dest, ok := db.Statement.Dest.(*[]channel.Channel); ok {
			*dest = []channel.Channel{{ID: chID, Status: "active"}}
		}
	})
	_ = db.Callback().Create().After("gorm:create").Register("test:rk_comp_ids_c", func(db *gorm.DB) {
		if db.Statement.Table == "knowledge" {
			db.AddError(errors.New("write knowledge boom"))
		}
	})
	p := "guides/comp-ids.md"
	req := dto.RecordKnowledgeRequest{
		ChannelID: chID.String(),
		SourceRef: "conv",
		Items:     json.RawMessage(fmt.Sprintf(`[{"ref":"k1","file_field":"f0","title":"t","description":"d","importance":0.8,"source_trust":0.7,"source":"s","document_path":%q}]`, p)),
	}
	_, err := svc.CreateKnowledgeRecords(context.Background(), req, map[string]UploadedKnowledgeFile{
		"f0": {FieldName: "f0", Filename: "comp-ids.md", Content: strings.NewReader("abc")},
	})
	code, _, details, internal := apperr.Resolve(err, apperr.CodeResourceNotFound)
	failure, ok := details.(*dto.CreateError)
	if code != apperr.CodeDocumentStoreError || !internal || !ok || failure.Outcome != "unknown" || len(failure.IDs) != 1 || tx.rollbacks != 1 {
		t.Fatalf("code=%d, internal=%v, details=%+v, tx=%+v, err=%v", code, internal, failure, tx, err)
	}
}
