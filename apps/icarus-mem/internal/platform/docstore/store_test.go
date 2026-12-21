package docstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
)

func newStore(t *testing.T, root string, limit int64) *LocalGitStore {
	t.Helper()
	s, err := NewLocalGitStore(StoreConfig{RootDir: root, MaxFileBytes: limit, GitAuthorName: "Doc Test", GitAuthorEmail: "doc@example.invalid"})
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func git(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Doc Test", "GIT_AUTHOR_EMAIL=doc@example.invalid", "GIT_COMMITTER_NAME=Doc Test", "GIT_COMMITTER_EMAIL=doc@example.invalid", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}
func stage(t *testing.T, s DocumentStore, name, content string) *StagedDocument {
	t.Helper()
	d, err := s.Stage(context.Background(), name, strings.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Cleanup() })
	return d
}
func begin(t *testing.T, s DocumentStore, d *StagedDocument, path *string) CommitSession {
	t.Helper()
	c, err := s.BeginCommit(context.Background(), d, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}
func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}
func assertMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected %s absent, got %v", path, err)
	}
}
func assertEmptyStaging(t *testing.T, root string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, ".icarus-mem", "staging"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("staging entries = %v, %v", entries, err)
	}
}

type brokenReader struct{}

func (brokenReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestStageStreamsHashAndCleanup(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 3)
	if s.MaxFileBytes() != 3 {
		t.Fatal("size limit not retained")
	}
	d := stage(t, s, "a.md", "abc")
	if d.SizeBytes != 3 || d.Filename != "a.md" || d.ContentHash != "sha256:ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatalf("metadata = %+v", d)
	}
	data, err := os.ReadFile(d.TempPath)
	if err != nil || string(data) != "abc" {
		t.Fatalf("staged data = %q, %v", data, err)
	}
	if filepath.Dir(d.TempPath) != filepath.Join(root, ".icarus-mem", "staging") {
		t.Fatal("wrong staging directory")
	}
	for range 2 {
		if err := d.Cleanup(); err != nil {
			t.Fatal(err)
		}
	}
	assertMissing(t, d.TempPath)
}

func TestStageRejectsInvalidContentAndCleansFiles(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 3)
	for _, tc := range []struct {
		name   string
		r      io.Reader
		target error
	}{
		{"nil", nil, apperr.ErrDocumentStore}, {"read failure", brokenReader{}, apperr.ErrDocumentStore}, {"oversize", strings.NewReader("abcd"), apperr.ErrDocumentTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := s.Stage(context.Background(), "a.md", tc.r); !errors.Is(err, tc.target) {
				t.Fatalf("error = %v", err)
			}
		})
	}
	_, err := s.Stage(context.Background(), "empty", strings.NewReader(""))
	var app *apperr.Error
	if !errors.As(err, &app) || app.Code != apperr.CodeInvalidArgument || app.Message != "上传文件内容不能为空" {
		t.Fatalf("empty error = %v", err)
	}
	assertEmptyStaging(t, root)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Stage(ctx, "a", strings.NewReader("a")); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel error = %v", err)
	}
	assertEmptyStaging(t, root)
}

func TestStoreRejectsInvalidConfig(t *testing.T) {
	for _, cfg := range []StoreConfig{{}, {RootDir: t.TempDir()}, {RootDir: t.TempDir(), MaxFileBytes: -1}, {RootDir: t.TempDir(), MaxFileBytes: 1<<63 - 1}} {
		if _, err := NewLocalGitStore(cfg); !errors.Is(err, apperr.ErrDocumentStore) {
			t.Fatalf("invalid config accepted: %+v, %v", cfg, err)
		}
	}
}

func TestBeginCommitInitializesAndVersionsDocument(t *testing.T) {
	root := filepath.Join(t.TempDir(), "wiki")
	s := newStore(t, root, 100)
	d := stage(t, s, `C:\uploads\笔记.md`, "abc")
	c := begin(t, s, d, nil)
	saved := c.Saved()
	if saved.DocumentPath != "raw/笔记.md" || saved.DocumentRevision != git(t, root, "rev-parse", "HEAD") || saved.ContentHash != d.ContentHash || saved.SizeBytes != 3 {
		t.Fatalf("saved = %+v", saved)
	}
	if git(t, root, "rev-list", "--count", "HEAD") != "2" {
		t.Fatal("missing baseline")
	}
	if git(t, root, "log", "-1", "--format=%s", "HEAD~1") != "wiki: initialize repository" {
		t.Fatal("wrong baseline message")
	}
	if git(t, root, "log", "-1", "--format=%s") != "knowledge: add raw/笔记.md" {
		t.Fatal("wrong document message")
	}
	if git(t, root, "log", "-1", "--format=%an <%ae>") != "Doc Test <doc@example.invalid>" {
		t.Fatal("wrong author")
	}
	if git(t, root, "status", "--porcelain") != "" {
		t.Fatal("dirty repository")
	}
	data, _ := os.ReadFile(filepath.Join(root, "index.md"))
	if string(data) != "# Wiki Index\n\n## Domains\n" {
		t.Fatalf("index = %q", data)
	}
	ignored, _ := os.ReadFile(filepath.Join(root, ".gitignore"))
	if !strings.Contains(string(ignored), ".icarus-mem/\n") {
		t.Fatal("staging not ignored")
	}
	assertMissing(t, d.TempPath)
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	d2 := stage(t, s, "笔记.md", "def")
	c2 := begin(t, s, d2, nil)
	if c2.Saved().DocumentPath != "raw/笔记-1.md" {
		t.Fatal(c2.Saved())
	}
}

func TestExplicitPathConflictAndValidation(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 100)
	path := "notes//a.md"
	c := begin(t, s, stage(t, s, "a", "abc"), &path)
	if c.Saved().DocumentPath != "notes/a.md" {
		t.Fatal(c.Saved())
	}
	_ = c.Close()
	before := git(t, root, "rev-parse", "HEAD")
	for _, tc := range []struct {
		path   string
		target error
	}{{"notes/a.md", apperr.ErrDocumentConflict}, {"../escape", apperr.ErrInvalidDocumentPath}, {".git/config", apperr.ErrInvalidDocumentPath}, {"index.md", apperr.ErrDocumentConflict}} {
		d := stage(t, s, "a", "def")
		if _, err := s.BeginCommit(context.Background(), d, &tc.path); !errors.Is(err, tc.target) {
			t.Fatalf("%q: %v", tc.path, err)
		}
		if _, err := os.Stat(d.TempPath); err != nil {
			t.Fatal("conflict consumed staging", err)
		}
	}
	if git(t, root, "rev-parse", "HEAD") != before || git(t, root, "status", "--porcelain") != "" {
		t.Fatal("failure changed repository")
	}
	c = begin(t, s, stage(t, s, "next", "abc"), nil)
	_ = c.Close()
}

func TestRollbackFirstBusinessCommitIsIdempotent(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 100)
	path := "nested/a.md"
	c := begin(t, s, stage(t, s, "a", "abc"), &path)
	parent := git(t, root, "rev-parse", "HEAD~1")
	for range 2 {
		if err := c.Rollback(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if git(t, root, "rev-parse", "HEAD") != parent || git(t, root, "status", "--porcelain") != "" {
		t.Fatal("rollback did not restore baseline")
	}
	assertMissing(t, filepath.Join(root, path))
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	c = begin(t, s, stage(t, s, "a", "abc"), &path)
	_ = c.Close()
}

func TestCommitAndRollbackPreserveUnrelatedChanges(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 100)
	c := begin(t, s, stage(t, s, "seed", "seed"), nil)
	_ = c.Close()
	mustWrite(t, filepath.Join(root, "other.txt"), "staged")
	git(t, root, "add", "--", "other.txt")
	mustWrite(t, filepath.Join(root, "index.md"), "local index changes")
	c = begin(t, s, stage(t, s, "a.md", "abc"), nil)
	if got := git(t, root, "diff-tree", "--no-commit-id", "--name-only", "-r", "HEAD"); got != "raw/a.md" {
		t.Fatalf("commit included unrelated paths: %s", got)
	}
	if err := c.Rollback(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := git(t, root, "diff", "--cached", "--name-only"); got != "other.txt" {
		t.Fatalf("unrelated staging lost: %s", got)
	}
	data, _ := os.ReadFile(filepath.Join(root, "index.md"))
	if string(data) != "local index changes" {
		t.Fatal("rollback overwrote unrelated file")
	}
}

func TestFailedCommitCleansAndReleasesLocks(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 100)
	c := begin(t, s, stage(t, s, "seed", "seed"), nil)
	_ = c.Close()
	before := git(t, root, "rev-parse", "HEAD")
	hook := filepath.Join(root, ".git", "hooks", "pre-commit")
	mustWrite(t, hook, "#!/bin/sh\nexit 1\n")
	if err := os.Chmod(hook, 0700); err != nil {
		t.Fatal(err)
	}
	path := "nested/a.md"
	_, err := s.BeginCommit(context.Background(), stage(t, s, "a", "abc"), &path)
	if !errors.Is(err, apperr.ErrDocumentStore) {
		t.Fatalf("commit error = %v", err)
	}
	assertMissing(t, filepath.Join(root, path))
	if git(t, root, "status", "--porcelain") != "" || git(t, root, "rev-parse", "HEAD") != before {
		t.Fatal("failed commit left changes")
	}
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	c = begin(t, s, stage(t, s, "a", "abc"), &path)
	_ = c.Close()
}

func TestRollbackRefusesChangedHead(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 100)
	c := begin(t, s, stage(t, s, "a", "abc"), nil)
	git(t, root, "commit", "--allow-empty", "-m", "external")
	head := git(t, root, "rev-parse", "HEAD")
	if err := c.Rollback(context.Background()); !errors.Is(err, apperr.ErrDocumentStore) {
		t.Fatalf("rollback = %v", err)
	}
	if git(t, root, "rev-parse", "HEAD") != head {
		t.Fatal("rollback discarded external commit")
	}
}

func TestSessionHoldsFileLockAndSerializesStores(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 100)
	c := begin(t, s, stage(t, s, "a.md", "abc"), nil)
	f, err := os.OpenFile(filepath.Join(root, ".icarus-mem", "ingest.lock"), os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); !errors.Is(err, syscall.EWOULDBLOCK) {
		t.Fatalf("session did not retain file lock: %v", err)
	}
	s2 := newStore(t, filepath.Join(root, "."), 100)
	d := stage(t, s2, "a.md", "def")
	done := make(chan error, 1)
	go func() {
		c2, err := s2.BeginCommit(context.Background(), d, nil)
		if err == nil {
			if c2.Saved().DocumentPath != "raw/a-1.md" {
				err = fmt.Errorf("collision not deduplicated: %+v", c2.Saved())
			}
			err = errors.Join(err, c2.Close())
		}
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("second writer bypassed lock: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	_ = c.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("lock not released")
	}
}

func TestConcurrentWritersChooseUniqueNames(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 100)
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for range 6 {
		d := stage(t, s, "same.md", "abc")
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := s.BeginCommit(context.Background(), d, nil)
			if err == nil {
				err = c.Close()
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"same.md", "same-1.md", "same-2.md", "same-3.md", "same-4.md", "same-5.md"} {
		if _, err := os.Stat(filepath.Join(root, "raw", name)); err != nil {
			t.Fatal(err)
		}
	}
	if git(t, root, "rev-list", "--count", "HEAD") != "7" {
		t.Fatal("lost commit")
	}
}

func TestSymlinkCannotEscapeDocumentRoot(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	s := newStore(t, root, 100)
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	path := "escape/a.md"
	if _, err := s.BeginCommit(context.Background(), stage(t, s, "a", "abc"), &path); !errors.Is(err, apperr.ErrInvalidDocumentPath) {
		t.Fatalf("symlink escape = %v", err)
	}
	assertMissing(t, filepath.Join(outside, "a.md"))
}

func TestFailedInitializationRestoresControlFilesAndIndex(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init")
	mustWrite(t, filepath.Join(root, ".gitignore"), "*.tmp")
	hook := filepath.Join(root, ".git", "hooks", "pre-commit")
	mustWrite(t, hook, "#!/bin/sh\nexit 1\n")
	if err := os.Chmod(hook, 0700); err != nil {
		t.Fatal(err)
	}
	s := newStore(t, root, 100)
	if _, err := s.BeginCommit(context.Background(), stage(t, s, "a.md", "abc"), nil); !errors.Is(err, apperr.ErrDocumentStore) {
		t.Fatalf("initialization error: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(root, ".gitignore"))
	if err != nil || string(data) != "*.tmp" {
		t.Fatalf("existing ignore not restored: %q, %v", data, err)
	}
	assertMissing(t, filepath.Join(root, "index.md"))
	assertMissing(t, filepath.Join(root, "raw"))
	if got := git(t, root, "diff", "--cached", "--name-only"); got != "" {
		t.Fatalf("failed initialization leaked index entries: %s", got)
	}
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	c := begin(t, s, stage(t, s, "a.md", "abc"), nil)
	_ = c.Close()
}

func TestCommitProcessFailureAfterRefUpdateRestoresParent(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 100)
	c := begin(t, s, stage(t, s, "seed", "seed"), nil)
	_ = c.Close()
	parent := git(t, root, "rev-parse", "HEAD")
	hook := filepath.Join(root, ".git", "hooks", "post-commit")
	mustWrite(t, hook, "#!/bin/sh\nkill -TERM \"$PPID\"\n")
	if err := os.Chmod(hook, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BeginCommit(context.Background(), stage(t, s, "failed.md", "abc"), nil); !errors.Is(err, apperr.ErrDocumentStore) {
		t.Fatalf("commit process error: %v", err)
	}
	if head := git(t, root, "rev-parse", "HEAD"); head != parent {
		t.Fatalf("failed commit advanced HEAD: %s", head)
	}
	assertMissing(t, filepath.Join(root, "raw", "failed.md"))
	if got := git(t, root, "status", "--porcelain"); got != "" {
		t.Fatalf("failed commit left changes: %s", got)
	}
}

func TestRejectsRedirectedWorktreeWithoutTouchingExternalFiles(t *testing.T) {
	root := t.TempDir()
	external := t.TempDir()
	s := newStore(t, root, 100)
	c := begin(t, s, stage(t, s, "seed", "seed"), nil)
	_ = c.Close()
	before := git(t, root, "rev-parse", "HEAD")
	mustWrite(t, filepath.Join(external, "index.md"), "external sentinel")
	git(t, root, "config", "core.worktree", external)
	if got, err := s.git(context.Background(), "rev-parse", "--show-toplevel"); err != nil || got != root {
		t.Fatalf("Git not pinned to root: %q, %v", got, err)
	}
	_, err := s.BeginCommit(context.Background(), stage(t, s, "a.md", "abc"), nil)
	if !errors.Is(err, apperr.ErrDocumentStore) {
		t.Fatalf("redirected worktree accepted: %v", err)
	}
	if got := git(t, root, "--work-tree="+root, "rev-parse", "HEAD"); got != before {
		t.Fatal("HEAD changed")
	}
	data, _ := os.ReadFile(filepath.Join(external, "index.md"))
	if string(data) != "external sentinel" {
		t.Fatal("external file changed")
	}
	assertMissing(t, filepath.Join(root, "raw", "a.md"))
	assertMissing(t, filepath.Join(external, "raw"))
	git(t, root, "config", "--unset", "core.worktree")
	c = begin(t, s, stage(t, s, "a.md", "abc"), nil)
	_ = c.Close()
}

func TestRejectsUnsupportedRepositoryLayouts(t *testing.T) {
	for _, layout := range []string{"gitfile", "bare"} {
		t.Run(layout, func(t *testing.T) {
			root := t.TempDir()
			s := newStore(t, root, 100)
			if layout == "gitfile" {
				mustWrite(t, filepath.Join(root, ".git"), "gitdir: /unsupported\n")
			} else {
				git(t, root, "init")
				git(t, root, "config", "core.bare", "true")
			}
			if _, err := s.BeginCommit(context.Background(), stage(t, s, "a.md", "abc"), nil); !errors.Is(err, apperr.ErrDocumentStore) {
				t.Fatalf("layout accepted: %v", err)
			}
			assertMissing(t, filepath.Join(root, "index.md"))
			assertMissing(t, filepath.Join(root, "raw"))
		})
	}
}

func TestLaterBeginFailureRestoresInitializationChanges(t *testing.T) {
	for _, failure := range []string{"conflict", "commit"} {
		t.Run(failure, func(t *testing.T) {
			root := t.TempDir()
			git(t, root, "init")
			mustWrite(t, filepath.Join(root, ".gitignore"), "*.tmp")
			mustWrite(t, filepath.Join(root, "occupied.md"), "existing")
			git(t, root, "add", "--", ".gitignore", "occupied.md")
			git(t, root, "commit", "-m", "existing repository")
			mustWrite(t, filepath.Join(root, "other.txt"), "preexisting staging")
			git(t, root, "add", "--", "other.txt")
			beforeStatus := git(t, root, "status", "--porcelain")
			beforeIndex, err := os.ReadFile(filepath.Join(root, ".git", "index"))
			if err != nil {
				t.Fatal(err)
			}
			beforeHead := git(t, root, "rev-parse", "HEAD")
			s := newStore(t, root, 100)
			path := "occupied.md"
			want := apperr.ErrDocumentConflict
			if failure == "commit" {
				path = "nested/a.md"
				want = apperr.ErrDocumentStore
				hook := filepath.Join(root, ".git", "hooks", "pre-commit")
				mustWrite(t, hook, "#!/bin/sh\nexit 1\n")
				if err := os.Chmod(hook, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.BeginCommit(context.Background(), stage(t, s, "a", "abc"), &path); !errors.Is(err, want) {
				t.Fatalf("BeginCommit = %v", err)
			}
			data, _ := os.ReadFile(filepath.Join(root, ".gitignore"))
			if string(data) != "*.tmp" {
				t.Fatalf("ignore changed: %q", data)
			}
			assertMissing(t, filepath.Join(root, "index.md"))
			assertMissing(t, filepath.Join(root, "raw"))
			afterIndex, _ := os.ReadFile(filepath.Join(root, ".git", "index"))
			if string(afterIndex) != string(beforeIndex) {
				t.Fatal("index bytes changed")
			}
			if got := git(t, root, "status", "--porcelain"); got != beforeStatus {
				t.Fatalf("worktree changed: %q, want %q", got, beforeStatus)
			}
			if git(t, root, "rev-parse", "HEAD") != beforeHead {
				t.Fatal("HEAD changed")
			}
		})
	}
}

func TestRollbackCanResumeAfterIndexFailure(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 100)
	c := begin(t, s, stage(t, s, "a.md", "abc"), nil)
	parent := git(t, root, "rev-parse", "HEAD~1")
	mustWrite(t, filepath.Join(root, "index.md"), "unrelated local edit")
	lock := filepath.Join(root, ".git", "index.lock")
	mustWrite(t, lock, "fault injection")
	if err := c.Rollback(context.Background()); !errors.Is(err, apperr.ErrDocumentStore) {
		t.Fatalf("expected index failure: %v", err)
	}
	if got := git(t, root, "rev-parse", "HEAD"); got != parent {
		t.Fatalf("fault was not after ref move: %s", got)
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := c.Rollback(context.Background()); err != nil {
			t.Fatalf("retry rollback: %v", err)
		}
	}
	assertMissing(t, filepath.Join(root, "raw", "a.md"))
	data, _ := os.ReadFile(filepath.Join(root, "index.md"))
	if string(data) != "unrelated local edit" {
		t.Fatal("lost unrelated edit")
	}
	if got := git(t, root, "diff", "--cached", "--name-only"); got != "" {
		t.Fatalf("document still staged: %q", got)
	}
}

func TestRollbackWithoutParentDeletesRefAndDocument(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init")
	if err := os.Mkdir(filepath.Join(root, "raw"), 0700); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(root, "raw", "first.md"), "abc")
	mustWrite(t, filepath.Join(root, ".gitignore"), ".icarus-mem/\n")
	git(t, root, "add", "--", "raw/first.md")
	git(t, root, "commit", "-m", "genuine root commit")
	revision := git(t, root, "rev-parse", "HEAD")
	s := newStore(t, root, 100)
	release, err := s.acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	c := &localCommitSession{store: s, saved: SavedDocument{DocumentPath: "raw/first.md", DocumentRevision: revision}, parent: "", release: release}
	defer c.Close()
	for range 2 {
		if err := c.Rollback(context.Background()); err != nil {
			t.Fatalf("root rollback: %v", err)
		}
	}
	assertMissing(t, filepath.Join(root, "raw", "first.md"))
	if got := git(t, root, "ls-files"); got != "" {
		t.Fatalf("root document remains staged: %s", got)
	}
	cmd := exec.Command("git", "-C", root, "rev-parse", "--verify", "HEAD")
	if err := cmd.Run(); err == nil {
		t.Fatal("root ref still exists")
	}
}

func TestBlockingHookTimesOutAndReleasesLocks(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 100)
	c := begin(t, s, stage(t, s, "seed", "seed"), nil)
	_ = c.Close()
	parent := git(t, root, "rev-parse", "HEAD")
	s.cfg.GitCommandTimeout = 150 * time.Millisecond
	hook := filepath.Join(root, ".git", "hooks", "pre-commit")
	mustWrite(t, hook, "#!/bin/sh\nsleep 60 &\nprintf '%s' \"$!\" > .icarus-mem/hook-child.pid\nwait\n")
	if err := os.Chmod(hook, 0700); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	_, err := s.BeginCommit(context.Background(), stage(t, s, "blocked.md", "abc"), nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("hook timeout error: %v", err)
	}
	if time.Since(started) > 3*time.Second {
		t.Fatal("Git/hook execution exceeded bound")
	}
	if git(t, root, "rev-parse", "HEAD") != parent {
		t.Fatal("timeout changed HEAD")
	}
	assertMissing(t, filepath.Join(root, "raw", "blocked.md"))
	assertMissing(t, filepath.Join(root, ".git", "index.lock"))
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	c = begin(t, s, stage(t, s, "after.md", "abc"), nil)
	_ = c.Close()
}

func TestRollbackResumesAfterFileCleanupFailure(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 100)
	c := begin(t, s, stage(t, s, "a.md", "abc"), nil)
	parent := git(t, root, "rev-parse", "HEAD~1")
	target := filepath.Join(root, "raw", "a.md")
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(target, "obstruction"), "fault")
	if err := c.Rollback(context.Background()); !errors.Is(err, apperr.ErrDocumentStore) {
		t.Fatalf("cleanup failure: %v", err)
	}
	if git(t, root, "rev-parse", "HEAD") != parent {
		t.Fatal("fault did not follow ref move")
	}
	if err := os.Remove(filepath.Join(target, "obstruction")); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := c.Rollback(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	assertMissing(t, target)
}

func TestRollbackRetryRejectsUnrelatedHeadAfterPartialFailure(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 100)
	c := begin(t, s, stage(t, s, "a.md", "abc"), nil)
	lock := filepath.Join(root, ".git", "index.lock")
	mustWrite(t, lock, "fault")
	if err := c.Rollback(context.Background()); err == nil {
		t.Fatal("expected failure")
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	git(t, root, "commit", "--allow-empty", "-m", "external after partial rollback")
	head := git(t, root, "rev-parse", "HEAD")
	if err := c.Rollback(context.Background()); !errors.Is(err, apperr.ErrDocumentStore) {
		t.Fatalf("external HEAD not rejected: %v", err)
	}
	if git(t, root, "rev-parse", "HEAD") != head {
		t.Fatal("external HEAD overwritten")
	}
}

func TestPostCommitTimeoutCompensatesPublishedRevision(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 100)
	c := begin(t, s, stage(t, s, "seed", "seed"), nil)
	_ = c.Close()
	parent := git(t, root, "rev-parse", "HEAD")
	s.cfg.GitCommandTimeout = 150 * time.Millisecond
	hook := filepath.Join(root, ".git", "hooks", "post-commit")
	mustWrite(t, hook, "#!/bin/sh\nsleep 60\n")
	if err := os.Chmod(hook, 0700); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	_, err := s.BeginCommit(context.Background(), stage(t, s, "a.md", "abc"), nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("post-commit timeout: %v", err)
	}
	if time.Since(started) > 3*time.Second {
		t.Fatal("timeout recovery exceeded bound")
	}
	if git(t, root, "rev-parse", "HEAD") != parent {
		t.Fatal("published commit was not compensated")
	}
	assertMissing(t, filepath.Join(root, "raw", "a.md"))
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	c = begin(t, s, stage(t, s, "after.md", "abc"), nil)
	_ = c.Close()
}

func TestDetachedHookChildCannotHoldOutputPipe(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 100)
	c := begin(t, s, stage(t, s, "seed", "seed"), nil)
	_ = c.Close()
	s.cfg.GitCommandTimeout = time.Second
	hook := filepath.Join(root, ".git", "hooks", "pre-commit")
	mustWrite(t, hook, "#!/bin/sh\nsleep 60 &\nprintf '%s' \"$!\" > .icarus-mem/detached.pid\nexit 0\n")
	if err := os.Chmod(hook, 0700); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	_, err := s.BeginCommit(context.Background(), stage(t, s, "a.md", "abc"), nil)
	if !errors.Is(err, exec.ErrWaitDelay) {
		t.Fatalf("expected inherited pipe timeout: %v", err)
	}
	if time.Since(started) > 3*time.Second {
		t.Fatal("inherited output pipe exceeded bound")
	}
	data, err := os.ReadFile(filepath.Join(root, ".icarus-mem", "detached.pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(data))
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Kill(pid, syscall.SIGKILL)
	deadline := time.NewTimer(500 * time.Millisecond)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		status, readErr := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
		if errors.Is(readErr, os.ErrNotExist) || strings.Contains(string(status), "State:\tZ") {
			break
		}
		select {
		case <-deadline.C:
			t.Fatalf("hook child %d still executing after pipe timeout", pid)
		case <-ticker.C:
		}
	}
}

func TestBeginCommitInvalidStageAndCancellationReleaseLocks(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 100)
	if _, err := s.BeginCommit(context.Background(), nil, nil); !errors.Is(err, apperr.ErrDocumentStore) {
		t.Fatalf("nil stage: %v", err)
	}
	d := stage(t, s, "a", "abc")
	if err := d.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BeginCommit(context.Background(), d, nil); !errors.Is(err, apperr.ErrDocumentStore) {
		t.Fatalf("missing stage: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.BeginCommit(ctx, stage(t, s, "a", "abc"), nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled commit: %v", err)
	}
	c := begin(t, s, stage(t, s, "a", "abc"), nil)
	_ = c.Close()
}

func TestBeginCommitBatchVersionsAndAutoDeduplicatesNames(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 100)
	explicit := "guides/sub.md"
	d1 := stage(t, s, "note.md", "first")
	d2 := stage(t, s, "note.md", "second")
	d3 := stage(t, s, "sub.md", "third")

	session, err := s.BeginCommitBatch(context.Background(), []BatchCommitItem{
		{Staged: d1},
		{Staged: d2},
		{Staged: d3, ExplicitPath: &explicit},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	saved := session.Saved()
	if len(saved) != 3 {
		t.Fatalf("saved count = %d, want 3", len(saved))
	}
	wantPaths := []string{"raw/note.md", "raw/note-1.md", "guides/sub.md"}
	wantContents := []string{"first", "second", "third"}
	head := git(t, root, "rev-parse", "HEAD")
	if count := git(t, root, "rev-list", "--count", "HEAD"); count != "2" {
		t.Fatalf("commit count = %s, want 2 (init + batch)", count)
	}
	for i := range saved {
		if saved[i].DocumentPath != wantPaths[i] || saved[i].DocumentRevision != head || saved[i].ContentHash == "" {
			t.Fatalf("saved[%d] = %+v", i, saved[i])
		}
		data, readErr := os.ReadFile(filepath.Join(root, filepath.FromSlash(wantPaths[i])))
		if readErr != nil || string(data) != wantContents[i] {
			t.Fatalf("file[%d] = %q, %v", i, data, readErr)
		}
	}
	if status := git(t, root, "status", "--porcelain"); status != "" {
		t.Fatalf("dirty worktree: %s", status)
	}
	assertEmptyStaging(t, root)
}

func TestBeginCommitBatchRejectsDuplicateExplicitAndConflictPaths(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 100)
	existing := "guides/exist.md"
	seed := begin(t, s, stage(t, s, "exist.md", "keep"), &existing)
	_ = seed.Close()
	headBefore := git(t, root, "rev-parse", "HEAD")

	dupA, dupB := "guides/dup.md", "./guides/dup.md"
	if _, err := s.BeginCommitBatch(context.Background(), []BatchCommitItem{
		{Staged: stage(t, s, "a.md", "a"), ExplicitPath: &dupA},
		{Staged: stage(t, s, "b.md", "b"), ExplicitPath: &dupB},
	}); !errors.Is(err, apperr.ErrDocumentConflict) {
		t.Fatalf("duplicate explicit paths = %v", err)
	}

	other := "guides/new.md"
	if _, err := s.BeginCommitBatch(context.Background(), []BatchCommitItem{
		{Staged: stage(t, s, "a.md", "a"), ExplicitPath: &other},
		{Staged: stage(t, s, "b.md", "b"), ExplicitPath: &existing},
	}); !errors.Is(err, apperr.ErrDocumentConflict) {
		t.Fatalf("conflict with existing = %v", err)
	}

	if got := git(t, root, "rev-parse", "HEAD"); got != headBefore {
		t.Fatalf("HEAD moved: %s != %s", got, headBefore)
	}
	assertMissing(t, filepath.Join(root, "guides", "new.md"))
	data, err := os.ReadFile(filepath.Join(root, "guides", "exist.md"))
	if err != nil || string(data) != "keep" {
		t.Fatalf("existing overwritten: %q, %v", data, err)
	}
}

func TestBeginCommitBatchRollbackRestoresHeadAndAllFiles(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 100)
	seedPath := "guides/seed.md"
	seed := begin(t, s, stage(t, s, "seed.md", "seed"), &seedPath)
	_ = seed.Close()
	headBefore := git(t, root, "rev-parse", "HEAD")

	p1, p2 := "guides/nested/one.md", "other/two.md"
	session, err := s.BeginCommitBatch(context.Background(), []BatchCommitItem{
		{Staged: stage(t, s, "one.md", "1"), ExplicitPath: &p1},
		{Staged: stage(t, s, "two.md", "2"), ExplicitPath: &p2},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	if err := session.Rollback(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := session.Rollback(context.Background()); err != nil {
		t.Fatalf("idempotent rollback failed: %v", err)
	}
	if got := git(t, root, "rev-parse", "HEAD"); got != headBefore {
		t.Fatalf("HEAD not restored: %s != %s", got, headBefore)
	}
	if status := git(t, root, "status", "--porcelain"); status != "" {
		t.Fatalf("worktree/index not clean: %s", status)
	}
	assertMissing(t, filepath.Join(root, "guides", "nested", "one.md"))
	assertMissing(t, filepath.Join(root, "guides", "nested"))
	assertMissing(t, filepath.Join(root, "other"))
	data, err := os.ReadFile(filepath.Join(root, "guides", "seed.md"))
	if err != nil || string(data) != "seed" {
		t.Fatalf("seed lost: %q, %v", data, err)
	}
}

func TestBeginCommitBatchPartialPlacementFailureCleansUp(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 100)
	seed := begin(t, s, stage(t, s, "seed.md", "seed"), nil)
	_ = seed.Close()

	badStage := stage(t, s, "two.md", "2")
	_ = badStage.Cleanup()
	goodPath := "guides/clean.md"
	_, err := s.BeginCommitBatch(context.Background(), []BatchCommitItem{
		{Staged: stage(t, s, "one.md", "1"), ExplicitPath: &goodPath},
		{Staged: badStage},
	})
	if !errors.Is(err, apperr.ErrDocumentStore) {
		t.Fatalf("expected document store error, got %v", err)
	}
	assertMissing(t, filepath.Join(root, "guides", "clean.md"))
	assertMissing(t, filepath.Join(root, "guides"))
	if status := git(t, root, "status", "--porcelain"); status != "" {
		t.Fatalf("dirty worktree after failed placement: %s", status)
	}
}

func TestBeginCommitBatchAutoThenExplicitRawDoesNotHang(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 100)
	rawPath := "raw"
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		_, err := s.BeginCommitBatch(ctx, []BatchCommitItem{
			{Staged: stage(t, s, "note.md", "1")},
			{Staged: stage(t, s, "raw.md", "2"), ExplicitPath: &rawPath},
		})
		done <- err
	}()

	select {
	case err := <-done:
		if !errors.Is(err, apperr.ErrDocumentConflict) {
			t.Fatalf("expected ErrDocumentConflict, got %v", err)
		}
	case <-ctx.Done():
		t.Fatal("BeginCommitBatch hung when auto-named item preceded explicit raw path")
	}
}

func TestBeginCommitBatchMidPlacementFailureCleansPlacedFiles(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	root := t.TempDir()
	s := newStore(t, root, 100)
	seed := begin(t, s, stage(t, s, "seed.md", "seed"), nil)
	_ = seed.Close()

	roDir := filepath.Join(root, "locked")
	if err := os.MkdirAll(roDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(roDir, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(roDir, 0700) })

	p1, p2 := "guides/first.md", "locked/second.md"
	_, err := s.BeginCommitBatch(context.Background(), []BatchCommitItem{
		{Staged: stage(t, s, "one.md", "1"), ExplicitPath: &p1},
		{Staged: stage(t, s, "two.md", "2"), ExplicitPath: &p2},
	})
	if !errors.Is(err, apperr.ErrDocumentStore) {
		t.Fatalf("expected document store error, got %v", err)
	}
	assertMissing(t, filepath.Join(root, "guides", "first.md"))
	assertMissing(t, filepath.Join(root, "guides"))
	if status := git(t, root, "status", "--porcelain"); status != "" {
		t.Fatalf("dirty worktree after mid-placement failure: %s", status)
	}
}

func TestBeginDeleteSessionDeletesTrackedAndIgnoresUntracked(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 100)
	p1, p2 := "guides/doc1.md", "guides/doc2.md"
	cs, err := s.BeginCommitBatch(context.Background(), []BatchCommitItem{
		{Staged: stage(t, s, "d1.md", "body1"), ExplicitPath: &p1},
		{Staged: stage(t, s, "d2.md", "body2"), ExplicitPath: &p2},
	})
	if err != nil {
		t.Fatal(err)
	}
	beforeHead := cs.Saved()[0].DocumentRevision
	_ = cs.Close()

	ds, err := s.BeginDeleteSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer ds.Close()

	if err := ds.Commit(context.Background(), []string{p1, "raw/missing.md", p1}); err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	if len(ds.DeletedPaths()) != 1 || ds.DeletedPaths()[0] != p1 {
		t.Fatalf("unexpected DeletedPaths: %v", ds.DeletedPaths())
	}
	if rev := ds.Revision(); rev == "" || rev == beforeHead {
		t.Fatalf("expected new revision after delete commit, got %q (before %q)", rev, beforeHead)
	}
	assertMissing(t, filepath.Join(root, p1))
	data, err := os.ReadFile(filepath.Join(root, p2))
	if err != nil || string(data) != "body2" {
		t.Fatalf("unrelated file altered: %q, %v", data, err)
	}
	if status := git(t, root, "status", "--porcelain"); status != "" {
		t.Fatalf("dirty worktree after delete commit: %s", status)
	}
	if count := git(t, root, "rev-list", "--count", beforeHead+"..HEAD"); count != "1" {
		t.Fatalf("expected 1 delete commit, got %s", count)
	}
}

func TestBeginDeleteSessionEmptyRepoOrNoTrackedProducesNoCommit(t *testing.T) {
	// 1. 尚未初始化 .git 的空目录
	emptyRoot := t.TempDir()
	s1 := newStore(t, emptyRoot, 100)
	ds1, err := s1.BeginDeleteSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := ds1.Commit(context.Background(), []string{"raw/orphan.md"}); err != nil {
		t.Fatalf("empty repo delete commit should succeed as no-op: %v", err)
	}
	if ds1.Revision() != "" || len(ds1.DeletedPaths()) != 0 {
		t.Fatalf("expected empty revision and deleted paths, got rev=%q paths=%v", ds1.Revision(), ds1.DeletedPaths())
	}
	if err := ds1.Close(); err != nil {
		t.Fatal(err)
	}
	assertMissing(t, filepath.Join(emptyRoot, ".git"))

	// 2. 已有仓库但全部路径未追踪，仍需持有写锁直到 Close
	root := t.TempDir()
	s2 := newStore(t, root, 100)
	seed := begin(t, s2, stage(t, s2, "seed.md", "seed"), nil)
	seedHead := seed.Saved().DocumentRevision
	_ = seed.Close()

	ds2, err := s2.BeginDeleteSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := ds2.Commit(context.Background(), []string{"raw/not-tracked.md"}); err != nil {
		t.Fatalf("untracked delete commit should succeed as no-op: %v", err)
	}
	if ds2.Revision() != "" || len(ds2.DeletedPaths()) != 0 {
		t.Fatalf("expected no commit for untracked files, got rev=%q paths=%v", ds2.Revision(), ds2.DeletedPaths())
	}
	if head := git(t, root, "rev-parse", "HEAD"); head != seedHead {
		t.Fatalf("HEAD moved on untracked delete: %s != %s", head, seedHead)
	}

	waitCtx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	if _, err := s2.BeginCommit(waitCtx, stage(t, s2, "blocked.md", "x"), nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected write lock held until Close, got %v", err)
	}
	if err := ds2.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestBeginDeleteSessionRollbackRestoresHeadIndexAndWorktreeFiles(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 100)
	p1, p2, keep := "guides/a.md", "guides/b.md", "guides/keep.md"
	cs, err := s.BeginCommitBatch(context.Background(), []BatchCommitItem{
		{Staged: stage(t, s, "a.md", "alpha"), ExplicitPath: &p1},
		{Staged: stage(t, s, "b.md", "beta"), ExplicitPath: &p2},
		{Staged: stage(t, s, "keep.md", "stay"), ExplicitPath: &keep},
	})
	if err != nil {
		t.Fatal(err)
	}
	beforeHead := cs.Saved()[0].DocumentRevision
	_ = cs.Close()

	ds, err := s.BeginDeleteSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer ds.Close()

	if err := ds.Commit(context.Background(), []string{p1, p2}); err != nil {
		t.Fatal(err)
	}
	assertMissing(t, filepath.Join(root, p1))
	assertMissing(t, filepath.Join(root, p2))

	if err := ds.Rollback(context.Background()); err != nil {
		t.Fatalf("Rollback failed: %v", err)
	}
	if err := ds.Rollback(context.Background()); err != nil {
		t.Fatalf("idempotent Rollback failed: %v", err)
	}
	if head := git(t, root, "rev-parse", "HEAD"); head != beforeHead {
		t.Fatalf("HEAD not restored: got %s want %s", head, beforeHead)
	}
	for path, want := range map[string]string{p1: "alpha", p2: "beta", keep: "stay"} {
		got, readErr := os.ReadFile(filepath.Join(root, path))
		if readErr != nil || string(got) != want {
			t.Fatalf("restored file %s = %q (%v), want %q", path, got, readErr, want)
		}
	}
	if status := git(t, root, "status", "--porcelain"); status != "" {
		t.Fatalf("dirty worktree after rollback: %s", status)
	}
}

func TestBeginDeleteSessionRejectsInvalidPathAndHoldsLockUntilClose(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 100)
	ds, err := s.BeginDeleteSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := ds.Commit(context.Background(), []string{"../escape.md"}); !errors.Is(err, apperr.ErrInvalidDocumentPath) {
		t.Fatalf("expected ErrInvalidDocumentPath, got %v", err)
	}

	waitCtx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	if _, err := s.BeginDeleteSession(waitCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected second session blocked while lock held, got %v", err)
	}
	if err := ds.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ds.Rollback(context.Background()); !errors.Is(err, apperr.ErrDocumentStore) {
		t.Fatalf("expected ErrDocumentStore on Rollback after Close, got %v", err)
	}
}

func TestBeginDeleteSessionRejectsDirtyTargetWithoutDestroyingEdits(t *testing.T) {
	for _, stagedEdit := range []bool{false, true} {
		name := "unstaged"
		if stagedEdit {
			name = "staged"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			s := newStore(t, root, 100)
			p := "guides/dirty.md"
			cs, err := s.BeginCommit(context.Background(), stage(t, s, "dirty.md", "v1"), &p)
			if err != nil {
				t.Fatal(err)
			}
			beforeHead := cs.Saved().DocumentRevision
			_ = cs.Close()

			edited := "v1-local-" + name
			mustWrite(t, filepath.Join(root, p), edited)
			if stagedEdit {
				git(t, root, "add", "--", p)
			}

			ds, err := s.BeginDeleteSession(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			defer ds.Close()

			if err := ds.Commit(context.Background(), []string{p}); !errors.Is(err, apperr.ErrDocumentStore) {
				t.Fatalf("expected ErrDocumentStore for dirty target, got %v", err)
			}
			got, readErr := os.ReadFile(filepath.Join(root, p))
			if readErr != nil || string(got) != edited {
				t.Fatalf("dirty local edit was destroyed: got=%q (%v) want=%q", got, readErr, edited)
			}
			if head := git(t, root, "rev-parse", "HEAD"); head != beforeHead {
				t.Fatalf("HEAD should not move on rejected dirty delete: %s != %s", head, beforeHead)
			}
		})
	}
}

func TestBeginDeleteSessionRejectsSymlinkedGitDirAndRedirectedWorktree(t *testing.T) {
	otherRoot := t.TempDir()
	otherStore := newStore(t, otherRoot, 100)
	p := "guides/other.md"
	cs, err := otherStore.BeginCommit(context.Background(), stage(t, otherStore, "other.md", "other"), &p)
	if err != nil {
		t.Fatal(err)
	}
	otherHead := cs.Saved().DocumentRevision
	_ = cs.Close()

	root := t.TempDir()
	if err := os.Symlink(filepath.Join(otherRoot, ".git"), filepath.Join(root, ".git")); err != nil {
		t.Fatal(err)
	}
	s := newStore(t, root, 100)
	ds, err := s.BeginDeleteSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer ds.Close()

	if err := ds.Commit(context.Background(), []string{p}); !errors.Is(err, apperr.ErrDocumentStore) {
		t.Fatalf("expected ErrDocumentStore on symlinked .git, got %v", err)
	}
	if head := git(t, otherRoot, "rev-parse", "HEAD"); head != otherHead {
		t.Fatalf("symlinked .git mutated target repo HEAD: %s != %s", head, otherHead)
	}

	// 验证 core.worktree 重定向被拒绝
	redirected := t.TempDir()
	outside := t.TempDir()
	sRedir := newStore(t, redirected, 100)
	cs2, err := sRedir.BeginCommit(context.Background(), stage(t, sRedir, "r.md", "r"), &p)
	if err != nil {
		t.Fatal(err)
	}
	_ = cs2.Close()
	git(t, redirected, "config", "core.worktree", outside)

	dsRedir, err := sRedir.BeginDeleteSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer dsRedir.Close()
	if err := dsRedir.Commit(context.Background(), []string{p}); !errors.Is(err, apperr.ErrDocumentStore) {
		t.Fatalf("expected ErrDocumentStore on redirected core.worktree, got %v", err)
	}
}

func TestBeginReplaceSessionReplacesTrackedFileAndCommits(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 100)
	p := "guides/doc.md"
	cs, err := s.BeginCommit(context.Background(), stage(t, s, "doc.md", "v1"), &p)
	if err != nil {
		t.Fatal(err)
	}
	v1Saved := cs.Saved()
	_ = cs.Close()

	rs, err := s.BeginReplaceSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()

	stagedV2 := stage(t, s, "new.md", "v2-updated")
	saved, err := rs.Commit(context.Background(), p, stagedV2)
	if err != nil {
		t.Fatalf("ReplaceSession.Commit failed: %v", err)
	}
	if saved.DocumentPath != p || saved.DocumentRevision == "" || saved.DocumentRevision == v1Saved.DocumentRevision ||
		saved.ContentHash != stagedV2.ContentHash || saved.SizeBytes != stagedV2.SizeBytes {
		t.Fatalf("unexpected saved doc: %+v (v1=%+v)", saved, v1Saved)
	}
	if rs.Saved() != saved {
		t.Fatalf("rs.Saved() mismatch: got=%+v want=%+v", rs.Saved(), saved)
	}
	got, err := os.ReadFile(filepath.Join(root, p))
	if err != nil || string(got) != "v2-updated" {
		t.Fatalf("file content not updated: %q, %v", got, err)
	}
	if status := git(t, root, "status", "--porcelain"); status != "" {
		t.Fatalf("dirty worktree after replace commit: %s", status)
	}
	assertEmptyStaging(t, root)
}

func TestBeginReplaceSessionRollbackRestoresPreviousContentAndHead(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 100)
	p := "guides/doc.md"
	cs, err := s.BeginCommit(context.Background(), stage(t, s, "doc.md", "v1-content"), &p)
	if err != nil {
		t.Fatal(err)
	}
	v1Head := cs.Saved().DocumentRevision
	_ = cs.Close()

	rs, err := s.BeginReplaceSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()

	if _, err := rs.Commit(context.Background(), p, stage(t, s, "doc.md", "v2-content")); err != nil {
		t.Fatal(err)
	}
	if err := rs.Rollback(context.Background()); err != nil {
		t.Fatalf("Rollback failed: %v", err)
	}
	if err := rs.Rollback(context.Background()); err != nil {
		t.Fatalf("idempotent Rollback failed: %v", err)
	}
	if head := git(t, root, "rev-parse", "HEAD"); head != v1Head {
		t.Fatalf("HEAD not restored: got %s want %s", head, v1Head)
	}
	got, err := os.ReadFile(filepath.Join(root, p))
	if err != nil || string(got) != "v1-content" {
		t.Fatalf("restored content mismatch: %q, %v", got, err)
	}
	if status := git(t, root, "status", "--porcelain"); status != "" {
		t.Fatalf("dirty worktree after rollback: %s", status)
	}
}

func TestBeginReplaceSessionInitializesOrWritesMissingTargetAndRejectsDirty(t *testing.T) {
	// 1. 尚未初始化的仓库，替换/写入缺失目标路径并回滚干净
	emptyRoot := t.TempDir()
	s1 := newStore(t, emptyRoot, 100)
	rs1, err := s1.BeginReplaceSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer rs1.Close()

	p := "raw/missing.md"
	saved, err := rs1.Commit(context.Background(), p, stage(t, s1, "missing.md", "fresh"))
	if err != nil || saved.DocumentPath != p || saved.DocumentRevision == "" {
		t.Fatalf("missing target replace failed: saved=%+v err=%v", saved, err)
	}
	if err := rs1.Rollback(context.Background()); err != nil {
		t.Fatalf("rollback missing target failed: %v", err)
	}
	assertMissing(t, filepath.Join(emptyRoot, p))

	// 2. 目标存在未追踪文件或已修改脏文件时拒绝，不覆盖本地内容
	root := t.TempDir()
	s2 := newStore(t, root, 100)
	cs, err := s2.BeginCommit(context.Background(), stage(t, s2, "seed.md", "seed"), &p)
	if err != nil {
		t.Fatal(err)
	}
	_ = cs.Close()
	mustWrite(t, filepath.Join(root, p), "dirty-edit")

	rs2, err := s2.BeginReplaceSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs2.Commit(context.Background(), p, stage(t, s2, "seed.md", "v2")); !errors.Is(err, apperr.ErrDocumentStore) {
		_ = rs2.Close()
		t.Fatalf("expected ErrDocumentStore on dirty file, got %v", err)
	}
	_ = rs2.Close()
	got, _ := os.ReadFile(filepath.Join(root, p))
	if string(got) != "dirty-edit" {
		t.Fatalf("dirty edit was overwritten: %q", got)
	}

	// 未追踪文件同样拒绝
	untrackedRel := "raw/untracked.md"
	mustWrite(t, filepath.Join(root, untrackedRel), "untracked-local")
	rs3, err := s2.BeginReplaceSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer rs3.Close()
	if _, err := rs3.Commit(context.Background(), untrackedRel, stage(t, s2, "u.md", "v2")); !errors.Is(err, apperr.ErrDocumentStore) {
		t.Fatalf("expected ErrDocumentStore on untracked existing file, got %v", err)
	}
	gotUntracked, _ := os.ReadFile(filepath.Join(root, untrackedRel))
	if string(gotUntracked) != "untracked-local" {
		t.Fatalf("untracked local file overwritten: %q", gotUntracked)
	}
}

func TestBeginReplaceSessionRejectsUnsafeRepoAndHoldsLock(t *testing.T) {
	otherRoot := t.TempDir()
	otherStore := newStore(t, otherRoot, 100)
	p := "guides/doc.md"
	cs, err := otherStore.BeginCommit(context.Background(), stage(t, otherStore, "d.md", "v1"), &p)
	if err != nil {
		t.Fatal(err)
	}
	_ = cs.Close()

	root := t.TempDir()
	if err := os.Symlink(filepath.Join(otherRoot, ".git"), filepath.Join(root, ".git")); err != nil {
		t.Fatal(err)
	}
	s := newStore(t, root, 100)
	rs, err := s.BeginReplaceSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Commit(context.Background(), "../escape.md", stage(t, s, "d.md", "v2")); !errors.Is(err, apperr.ErrInvalidDocumentPath) {
		t.Fatalf("expected ErrInvalidDocumentPath, got %v", err)
	}
	if _, err := rs.Commit(context.Background(), p, stage(t, s, "d.md", "v2")); !errors.Is(err, apperr.ErrDocumentStore) {
		t.Fatalf("expected ErrDocumentStore on symlinked .git, got %v", err)
	}

	waitCtx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	if _, err := s.BeginReplaceSession(waitCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected write lock held until Close, got %v", err)
	}
	if err := rs.Close(); err != nil {
		t.Fatal(err)
	}
	if err := rs.Rollback(context.Background()); !errors.Is(err, apperr.ErrDocumentStore) {
		t.Fatalf("expected ErrDocumentStore on Rollback after Close, got %v", err)
	}
}

func TestBeginReplaceSessionRollbackPreservesOriginalBytesAndMode(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 100)
	p := "guides/crlf.md"
	origBytes := "line1\r\nline2\r\n"
	cs, err := s.BeginCommit(context.Background(), stage(t, s, "crlf.md", origBytes), &p)
	if err != nil {
		t.Fatal(err)
	}
	_ = cs.Close()

	// 开启 core.autocrlf=input 并修改文件权限位，确保纯 git checkout 无法保留原 CRLF 字节与权限
	git(t, root, "config", "core.autocrlf", "input")
	target := filepath.Join(root, p)
	if err := os.Chmod(target, 0640); err != nil {
		t.Fatal(err)
	}

	rs, err := s.BeginReplaceSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()

	if _, err := rs.Commit(context.Background(), p, stage(t, s, "crlf.md", "v2\n")); err != nil {
		t.Fatal(err)
	}
	if err := rs.Rollback(context.Background()); err != nil {
		t.Fatalf("Rollback failed: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != origBytes {
		t.Fatalf("Rollback did not preserve exact original CRLF bytes: got=%q want=%q err=%v", got, origBytes, err)
	}
	info, err := os.Stat(target)
	if err != nil || info.Mode().Perm() != 0640 {
		t.Fatalf("Rollback did not preserve original mode 0640: got=%v err=%v", info.Mode().Perm(), err)
	}
}

func TestReadFileReadsContentAndRejectsUnsafePaths(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, 64)
	p := "guides/hello.md"
	cs, err := s.BeginCommit(context.Background(), stage(t, s, "hello.md", "hello-wiki"), &p)
	if err != nil {
		t.Fatal(err)
	}
	_ = cs.Close()

	data, err := s.ReadFile(context.Background(), p)
	if err != nil || string(data) != "hello-wiki" {
		t.Fatalf("ReadFile failed: data=%q err=%v", data, err)
	}

	if _, err := s.ReadFile(context.Background(), "../escape.md"); !errors.Is(err, apperr.ErrInvalidDocumentPath) {
		t.Fatalf("expected ErrInvalidDocumentPath, got %v", err)
	}
	if _, err := s.ReadFile(context.Background(), "guides/missing.md"); !errors.Is(err, apperr.ErrDocumentStore) {
		t.Fatalf("expected ErrDocumentStore on missing file, got %v", err)
	}

	// symlink 越界拒绝
	outside := filepath.Join(t.TempDir(), "secret.txt")
	mustWrite(t, outside, "secret")
	sym := filepath.Join(root, "guides", "sym.md")
	if err := os.Symlink(outside, sym); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadFile(context.Background(), "guides/sym.md"); !errors.Is(err, apperr.ErrInvalidDocumentPath) {
		t.Fatalf("expected ErrInvalidDocumentPath on symlink, got %v", err)
	}

	// 中间目录软链同样拒绝，且多级正常目录可读取
	outsideDir := t.TempDir()
	mustWrite(t, filepath.Join(outsideDir, "leaf.md"), "leak")
	if err := os.Symlink(outsideDir, filepath.Join(root, "guides", "linkdir")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadFile(context.Background(), "guides/linkdir/leaf.md"); !errors.Is(err, apperr.ErrInvalidDocumentPath) {
		t.Fatalf("expected ErrInvalidDocumentPath on symlink dir, got %v", err)
	}
	deep := "a/b/c/deep.md"
	csDeep, err := s.BeginCommit(context.Background(), stage(t, s, "deep.md", "deep-ok"), &deep)
	if err != nil {
		t.Fatal(err)
	}
	_ = csDeep.Close()
	if gotDeep, err := s.ReadFile(context.Background(), deep); err != nil || string(gotDeep) != "deep-ok" {
		t.Fatalf("ReadFile deep path failed: %q %v", gotDeep, err)
	}
}
