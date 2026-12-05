package docstore

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
)

// StagedDocument owns a temporary file until it is committed or cleaned up.
type StagedDocument struct {
	TempPath    string
	Filename    string
	ContentHash string
	SizeBytes   int64
	cleanupOnce sync.Once
	cleanupErr  error
}

// Cleanup removes the staging file at most once, including after a rename.
func (s *StagedDocument) Cleanup() error {
	if s == nil {
		return nil
	}
	s.cleanupOnce.Do(func() {
		if s.TempPath == "" {
			return
		}
		s.cleanupErr = os.Remove(s.TempPath)
		if errors.Is(s.cleanupErr, os.ErrNotExist) {
			s.cleanupErr = nil
		}
	})
	return s.cleanupErr
}

type SavedDocument struct {
	DocumentPath     string
	DocumentRevision string
	ContentHash      string
	SizeBytes        int64
}

// CommitSession retains the repository write lock through database compensation.
type CommitSession interface {
	Saved() SavedDocument
	Rollback(ctx context.Context) error
	Close() error
}

// BatchCommitItem 描述批量提交中的单个已暂存文档及其可选目标相对路径。
type BatchCommitItem struct {
	Staged       *StagedDocument
	ExplicitPath *string
}

// BatchCommitSession 在单次仓库写锁和单次 Git 提交内管理多篇文档及其整批回滚。
type BatchCommitSession interface {
	Saved() []SavedDocument
	Rollback(ctx context.Context) error
	Close() error
}

// DeleteSession 在单次仓库写锁内管理知识文档的批量删除提交与整批回滚。
type DeleteSession interface {
	Commit(ctx context.Context, paths []string) error
	DeletedPaths() []string
	Revision() string
	Rollback(ctx context.Context) error
	Close() error
}

// ReplaceSession 在单次仓库写锁内管理已有知识文档的替换提交与无损回滚。
type ReplaceSession interface {
	Commit(ctx context.Context, targetRel string, staged *StagedDocument) (SavedDocument, error)
	Saved() SavedDocument
	Rollback(ctx context.Context) error
	Close() error
}

type DocumentStore interface {
	MaxFileBytes() int64
	Stage(ctx context.Context, filename string, reader io.Reader) (*StagedDocument, error)
	ReadFile(ctx context.Context, relPath string) ([]byte, error)
	BeginCommit(ctx context.Context, staged *StagedDocument, explicitPath *string) (CommitSession, error)
	BeginCommitBatch(ctx context.Context, items []BatchCommitItem) (BatchCommitSession, error)
	BeginDeleteSession(ctx context.Context) (DeleteSession, error)
	BeginReplaceSession(ctx context.Context) (ReplaceSession, error)
}

type StoreConfig struct {
	RootDir        string
	MaxFileBytes   int64
	GitAuthorName  string
	GitAuthorEmail string
	// GitCommandTimeout bounds each subprocess and cancellation-independent recovery.
	// Zero selects the 30-second default.
	GitCommandTimeout time.Duration
}

type LocalGitStore struct {
	cfg   StoreConfig
	mutex *sync.Mutex
}

var _ DocumentStore = (*LocalGitStore)(nil)

// NewLocalGitStore resolves root aliases so all local instances share a lock.
// It creates the root, but Git initialization is deferred until BeginCommit.
func NewLocalGitStore(cfg StoreConfig) (*LocalGitStore, error) {
	if strings.TrimSpace(cfg.RootDir) == "" || cfg.MaxFileBytes <= 0 || cfg.MaxFileBytes == math.MaxInt64 {
		return nil, storeError("invalid document store configuration", nil)
	}
	root, err := filepath.Abs(cfg.RootDir)
	if err != nil {
		return nil, storeError("resolve root", err)
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, storeError("create root", err)
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return nil, storeError("resolve root symlinks", err)
	}
	cfg.RootDir = root
	if cfg.GitAuthorName == "" {
		cfg.GitAuthorName = "icarus-mem"
	}
	if cfg.GitAuthorEmail == "" {
		cfg.GitAuthorEmail = "icarus-mem@local"
	}
	mutex, _ := rootMutexes.LoadOrStore(root, &sync.Mutex{})
	return &LocalGitStore{cfg: cfg, mutex: mutex.(*sync.Mutex)}, nil
}

func (s *LocalGitStore) MaxFileBytes() int64 { return s.cfg.MaxFileBytes }

// Stage bounds bytes read from the caller and never takes the repository lock.
func (s *LocalGitStore) Stage(ctx context.Context, filename string, reader io.Reader) (_ *StagedDocument, retErr error) {
	if reader == nil || s.cfg.RootDir == "" {
		return nil, storeError("invalid staging input", nil)
	}
	if err := ctx.Err(); err != nil {
		return nil, storeError("stage canceled", err)
	}
	dir, err := s.privateDir("staging")
	if err != nil {
		return nil, storeError("prepare staging", err)
	}
	file, err := os.CreateTemp(dir, "document-*")
	if err != nil {
		return nil, storeError("create staging file", err)
	}
	defer func() {
		_ = file.Close()
		if retErr != nil {
			_ = os.Remove(file.Name())
		}
	}()
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(contextReader{ctx, reader}, s.cfg.MaxFileBytes+1))
	if err != nil {
		return nil, storeError("copy staging content", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, storeError("stage canceled", err)
	}
	if n == 0 {
		return nil, apperr.New(apperr.CodeInvalidArgument, "上传文件内容不能为空", nil)
	}
	if n > s.cfg.MaxFileBytes {
		return nil, apperr.ErrDocumentTooLarge
	}
	if err := file.Sync(); err != nil {
		return nil, storeError("sync staging file", err)
	}
	if err := file.Close(); err != nil {
		return nil, storeError("close staging file", err)
	}
	return &StagedDocument{TempPath: file.Name(), Filename: filename, ContentHash: fmt.Sprintf("sha256:%x", hash.Sum(nil)), SizeBytes: n}, nil
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

func storeError(operation string, cause error) error {
	if cause == nil {
		return fmt.Errorf("%w: %s", apperr.ErrDocumentStore, operation)
	}
	return fmt.Errorf("%w: %s: %w", apperr.ErrDocumentStore, operation, cause)
}

func compensationError(cause error) error {
	if cause == nil {
		return nil
	}
	return storeError("compensation incomplete", errors.Join(apperr.ErrCompensationIncomplete, cause))
}

func (s *LocalGitStore) targetPath(rel string) (string, error) {
	target := s.cfg.RootDir
	parts := strings.Split(rel, "/")
	for i, part := range parts {
		target = filepath.Join(target, part)
		info, err := os.Lstat(target)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", apperr.ErrInvalidDocumentPath
		}
		if i == len(parts)-1 || !info.IsDir() {
			return "", apperr.ErrDocumentConflict
		}
	}
	return target, nil
}

// BeginCommit publishes exactly one document, retaining locks in the session.
func (s *LocalGitStore) BeginCommit(ctx context.Context, staged *StagedDocument, explicitPath *string) (_ CommitSession, retErr error) {
	if staged == nil {
		return nil, storeError("missing staged document", nil)
	}
	var rel string
	if explicitPath != nil {
		var err error
		rel, err = NormalizePath(*explicitPath)
		if err != nil {
			return nil, err
		}
	}
	release, err := s.acquire(ctx)
	if err != nil {
		return nil, storeError("acquire write lock", err)
	}
	defer func() {
		if retErr != nil {
			retErr = errors.Join(retErr, release())
		}
	}()
	stagingDir, err := s.privateDir("staging")
	if err != nil {
		return nil, storeError("check staging directory", err)
	}
	info, err := os.Lstat(staged.TempPath)
	if err != nil || !info.Mode().IsRegular() || filepath.Dir(staged.TempPath) != stagingDir {
		return nil, storeError("invalid staged file", err)
	}
	var undoInitialization func() error
	defer func() {
		if retErr != nil && undoInitialization != nil {
			retErr = errors.Join(retErr, compensationError(undoInitialization()))
		}
	}()
	if err := s.initialize(ctx, &undoInitialization); err != nil {
		return nil, storeError("initialize repository", err)
	}
	parent, err := s.git(ctx, "rev-parse", "HEAD")
	if err != nil {
		return nil, storeError("read parent revision", err)
	}
	var target string
	if explicitPath != nil {
		target, err = s.targetPath(rel)
	} else {
		base := SanitizeUploadFilename(staged.Filename)
		ext := path.Ext(base)
		stem := strings.TrimSuffix(base, ext)
		for suffix := 0; ; suffix++ {
			name := base
			if suffix > 0 {
				name = fmt.Sprintf("%s-%d%s", stem, suffix, ext)
			}
			rel = path.Join("raw", name)
			target, err = s.targetPath(rel)
			if !errors.Is(err, apperr.ErrDocumentConflict) {
				break
			}
		}
	}
	if err != nil {
		if errors.Is(err, apperr.ErrDocumentConflict) || errors.Is(err, apperr.ErrInvalidDocumentPath) {
			return nil, err
		}
		return nil, storeError("select target path", err)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return nil, storeError("create document directory", err)
	}
	placed := false
	commitAttempted := false
	defer func() {
		if retErr != nil {
			// Cleanup cannot inherit a canceled request, otherwise the index may leak.
			cleanCtx := context.WithoutCancel(ctx)
			if commitAttempted {
				head, headErr := s.git(cleanCtx, "rev-parse", "HEAD")
				if headErr != nil {
					retErr = errors.Join(retErr, compensationError(headErr))
					return
				}
				if head != parent {
					actualParent, parentErr := s.git(cleanCtx, "rev-parse", "HEAD~1")
					if parentErr != nil || actualParent != parent {
						retErr = errors.Join(retErr, compensationError(storeError("HEAD changed during failed commit", parentErr)))
						return
					}
					compensation := &localCommitSession{store: s, parent: parent, saved: SavedDocument{DocumentPath: rel, DocumentRevision: head}}
					if err := compensation.Rollback(cleanCtx); err != nil {
						retErr = errors.Join(retErr, compensationError(err))
						return
					}
				}
			}
			if placed {
				_, resetErr := s.git(cleanCtx, "reset", parent, "--", rel)
				removeErr := os.Remove(target)
				if errors.Is(removeErr, os.ErrNotExist) {
					removeErr = nil
				}
				retErr = errors.Join(retErr, compensationError(errors.Join(resetErr, removeErr)))
			}
			s.removeEmptyParents(filepath.Dir(target))
		}
	}()
	if err := moveDocument(staged.TempPath, target); err != nil {
		return nil, storeError("publish staged file", err)
	}
	placed = true
	if err := ctx.Err(); err != nil {
		return nil, storeError("commit canceled", err)
	}
	if _, err := s.git(context.WithoutCancel(ctx), "add", "--", rel); err != nil {
		return nil, storeError("stage document in Git", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, storeError("commit canceled", err)
	}
	// --only prevents pre-existing staged files from entering this commit.
	// Let Git finish its ref update, then compensate if the request was canceled.
	commitAttempted = true
	if _, err := s.git(context.WithoutCancel(ctx), "commit", "--only", "-m", "knowledge: add "+rel, "--", rel); err != nil {
		return nil, storeError("commit document", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, storeError("commit canceled", err)
	}
	// Once commit succeeds, finish recording its revision even if the caller cancels.
	revision, err := s.git(context.WithoutCancel(ctx), "rev-parse", "HEAD")
	if err != nil {
		return nil, storeError("read document revision", err)
	}
	return &localCommitSession{store: s, saved: SavedDocument{DocumentPath: rel, DocumentRevision: revision, ContentHash: staged.ContentHash, SizeBytes: staged.SizeBytes}, parent: parent, release: release}, nil
}

// BeginCommitBatch 在单次仓库写锁和单次 Git 提交内发布多篇文档，任一失败整批撤回。
func (s *LocalGitStore) BeginCommitBatch(ctx context.Context, items []BatchCommitItem) (_ BatchCommitSession, retErr error) {
	if len(items) == 0 {
		return nil, storeError("missing staged documents", nil)
	}
	seenStaged := make(map[*StagedDocument]bool, len(items))
	seenTemp := make(map[string]bool, len(items))
	explicitRels := make([]*string, len(items))
	planned := make(map[string]bool, len(items))
	for i, item := range items {
		if item.Staged == nil || seenStaged[item.Staged] || item.Staged.TempPath == "" || seenTemp[item.Staged.TempPath] {
			return nil, storeError("invalid staged document in batch", nil)
		}
		seenStaged[item.Staged] = true
		seenTemp[item.Staged.TempPath] = true
		if item.ExplicitPath != nil {
			rel, err := NormalizePath(*item.ExplicitPath)
			if err != nil {
				return nil, err
			}
			if planned[rel] || hasBatchPathConflict(planned, rel) {
				return nil, apperr.ErrDocumentConflict
			}
			planned[rel] = true
			explicitRels[i] = &rel
		}
	}

	release, err := s.acquire(ctx)
	if err != nil {
		return nil, storeError("acquire write lock", err)
	}
	defer func() {
		if retErr != nil {
			retErr = errors.Join(retErr, release())
		}
	}()

	stagingDir, err := s.privateDir("staging")
	if err != nil {
		return nil, storeError("check staging directory", err)
	}
	for _, item := range items {
		info, statErr := os.Lstat(item.Staged.TempPath)
		if statErr != nil || !info.Mode().IsRegular() || filepath.Dir(item.Staged.TempPath) != stagingDir {
			return nil, storeError("invalid staged file", statErr)
		}
	}

	var undoInitialization func() error
	defer func() {
		if retErr != nil && undoInitialization != nil {
			retErr = errors.Join(retErr, compensationError(undoInitialization()))
		}
	}()
	if err := s.initialize(ctx, &undoInitialization); err != nil {
		return nil, storeError("initialize repository", err)
	}
	parent, err := s.git(ctx, "rev-parse", "HEAD")
	if err != nil {
		return nil, storeError("read parent revision", err)
	}

	rels := make([]string, len(items))
	targets := make([]string, len(items))
	// 先校验全部显式路径（包含与现有目录 raw、控制文件的冲突），再规划自动路径，避免被非法显式前缀阻塞。
	for i := range items {
		if explicitRels[i] == nil {
			continue
		}
		rel := *explicitRels[i]
		target, pathErr := s.targetPath(rel)
		if pathErr != nil {
			if errors.Is(pathErr, apperr.ErrDocumentConflict) || errors.Is(pathErr, apperr.ErrInvalidDocumentPath) {
				return nil, pathErr
			}
			return nil, storeError("select target path", pathErr)
		}
		rels[i] = rel
		targets[i] = target
	}
	for i, item := range items {
		if explicitRels[i] != nil {
			continue
		}
		var rel, target string
		base := SanitizeUploadFilename(item.Staged.Filename)
		ext := path.Ext(base)
		stem := strings.TrimSuffix(base, ext)
		for suffix := 0; ; suffix++ {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, storeError("select target path", ctxErr)
			}
			name := base
			if suffix > 0 {
				name = fmt.Sprintf("%s-%d%s", stem, suffix, ext)
			}
			rel = path.Join("raw", name)
			if planned[rel] || hasBatchPathConflict(planned, rel) {
				continue
			}
			target, err = s.targetPath(rel)
			if !errors.Is(err, apperr.ErrDocumentConflict) {
				break
			}
		}
		if err != nil {
			if errors.Is(err, apperr.ErrDocumentConflict) || errors.Is(err, apperr.ErrInvalidDocumentPath) {
				return nil, err
			}
			return nil, storeError("select target path", err)
		}
		planned[rel] = true
		rels[i] = rel
		targets[i] = target
	}

	placedCount := 0
	commitAttempted := false
	defer func() {
		if retErr == nil {
			return
		}
		cleanCtx := context.WithoutCancel(ctx)
		if commitAttempted {
			head, headErr := s.git(cleanCtx, "rev-parse", "HEAD")
			if headErr != nil {
				retErr = errors.Join(retErr, compensationError(headErr))
				return
			}
			if head != parent {
				actualParent, parentErr := s.git(cleanCtx, "rev-parse", "HEAD~1")
				if parentErr != nil || actualParent != parent {
					retErr = errors.Join(retErr, compensationError(storeError("HEAD changed during failed commit", parentErr)))
					return
				}
				saved := make([]SavedDocument, len(rels))
				for i, rel := range rels {
					saved[i] = SavedDocument{DocumentPath: rel, DocumentRevision: head}
				}
				compensation := &localBatchCommitSession{store: s, parent: parent, saved: saved}
				if rbErr := compensation.Rollback(cleanCtx); rbErr != nil {
					retErr = errors.Join(retErr, compensationError(rbErr))
					return
				}
				return
			}
		}
		if placedCount > 0 {
			placedRels := rels[:placedCount]
			args := append([]string{"reset", parent, "--"}, placedRels...)
			_, resetErr := s.git(cleanCtx, args...)
			var removeErr error
			for i := 0; i < placedCount; i++ {
				if rmErr := os.Remove(targets[i]); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
					removeErr = errors.Join(removeErr, rmErr)
				}
				s.removeEmptyParents(filepath.Dir(targets[i]))
			}
			retErr = errors.Join(retErr, compensationError(errors.Join(resetErr, removeErr)))
		}
	}()

	for i, item := range items {
		if err := os.MkdirAll(filepath.Dir(targets[i]), 0700); err != nil {
			return nil, storeError("create document directory", err)
		}
		if err := moveDocument(item.Staged.TempPath, targets[i]); err != nil {
			return nil, storeError("publish staged file", err)
		}
		placedCount++
		if err := ctx.Err(); err != nil {
			return nil, storeError("commit canceled", err)
		}
	}

	addArgs := append([]string{"add", "--"}, rels...)
	if _, err := s.git(context.WithoutCancel(ctx), addArgs...); err != nil {
		return nil, storeError("stage documents in Git", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, storeError("commit canceled", err)
	}

	commitAttempted = true
	commitArgs := append([]string{"commit", "--only", "-m", "knowledge: add batch", "--"}, rels...)
	if _, err := s.git(context.WithoutCancel(ctx), commitArgs...); err != nil {
		return nil, storeError("commit documents", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, storeError("commit canceled", err)
	}

	revision, err := s.git(context.WithoutCancel(ctx), "rev-parse", "HEAD")
	if err != nil {
		return nil, storeError("read document revision", err)
	}
	saved := make([]SavedDocument, len(items))
	for i, item := range items {
		saved[i] = SavedDocument{
			DocumentPath:     rels[i],
			DocumentRevision: revision,
			ContentHash:      item.Staged.ContentHash,
			SizeBytes:        item.Staged.SizeBytes,
		}
	}
	return &localBatchCommitSession{store: s, saved: saved, parent: parent, release: release}, nil
}

// BeginDeleteSession 获取仓库写锁并返回两阶段删除会话，实际 git rm 与 commit 由 Commit(ctx, paths) 触发。
func (s *LocalGitStore) BeginDeleteSession(ctx context.Context) (DeleteSession, error) {
	if s.cfg.RootDir == "" {
		return nil, storeError("invalid document store configuration", nil)
	}
	release, err := s.acquire(ctx)
	if err != nil {
		return nil, storeError("acquire write lock", err)
	}
	return &localDeleteSession{store: s, release: release}, nil
}

// BeginReplaceSession 获取仓库写锁并返回两阶段文档替换会话，实际覆盖与 Git 提交由 Commit 触发。
func (s *LocalGitStore) BeginReplaceSession(ctx context.Context) (ReplaceSession, error) {
	if s.cfg.RootDir == "" {
		return nil, storeError("invalid document store configuration", nil)
	}
	release, err := s.acquire(ctx)
	if err != nil {
		return nil, storeError("acquire write lock", err)
	}
	return &localReplaceSession{store: s, release: release}, nil
}

// ReadFile 在路径安全校验与仓库锁保护下使用 openat+O_NOFOLLOW 无竞争读取已发布知识文档字节。
func (s *LocalGitStore) ReadFile(ctx context.Context, relPath string) ([]byte, error) {
	if s.cfg.RootDir == "" {
		return nil, storeError("invalid document store configuration", nil)
	}
	rel, err := NormalizePath(relPath)
	if err != nil {
		return nil, err
	}
	release, err := s.acquire(ctx)
	if err != nil {
		return nil, storeError("acquire store lock", err)
	}
	defer func() { _ = release() }()

	dirFD, err := syscall.Open(s.cfg.RootDir, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, storeError("open document root", err)
	}
	parts := strings.Split(rel, "/")
	for i := 0; i < len(parts)-1; i++ {
		nextFD, openErr := syscall.Openat(dirFD, parts[i], syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
		_ = syscall.Close(dirFD)
		if openErr != nil {
			if errors.Is(openErr, syscall.ELOOP) {
				return nil, apperr.ErrInvalidDocumentPath
			}
			if errors.Is(openErr, syscall.ENOENT) {
				return nil, storeError("document not found", os.ErrNotExist)
			}
			return nil, storeError("open document directory", openErr)
		}
		var st syscall.Stat_t
		if statErr := syscall.Fstat(nextFD, &st); statErr != nil {
			_ = syscall.Close(nextFD)
			return nil, storeError("stat document directory", statErr)
		}
		if st.Mode&syscall.S_IFMT != syscall.S_IFDIR {
			_ = syscall.Close(nextFD)
			return nil, storeError("invalid document parent path", nil)
		}
		dirFD = nextFD
	}
	leafFD, openErr := syscall.Openat(dirFD, parts[len(parts)-1], syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	_ = syscall.Close(dirFD)
	if openErr != nil {
		if errors.Is(openErr, syscall.ELOOP) {
			return nil, apperr.ErrInvalidDocumentPath
		}
		if errors.Is(openErr, syscall.ENOENT) {
			return nil, storeError("document not found", os.ErrNotExist)
		}
		return nil, storeError("open document", openErr)
	}

	file := os.NewFile(uintptr(leafFD), rel)
	defer file.Close()
	fileInfo, statErr := file.Stat()
	if statErr != nil {
		return nil, storeError("stat document", statErr)
	}
	if !fileInfo.Mode().IsRegular() {
		return nil, storeError("target document is not a regular file", nil)
	}
	if fileInfo.Size() > s.cfg.MaxFileBytes {
		return nil, apperr.ErrDocumentTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(contextReader{ctx, file}, s.cfg.MaxFileBytes+1))
	if err != nil {
		return nil, storeError("read document", err)
	}
	if int64(len(data)) > s.cfg.MaxFileBytes {
		return nil, apperr.ErrDocumentTooLarge
	}
	return data, nil
}

func hasBatchPathConflict(planned map[string]bool, rel string) bool {
	for existing := range planned {
		if strings.HasPrefix(existing, rel+"/") || strings.HasPrefix(rel, existing+"/") {
			return true
		}
	}
	return false
}

func moveDocument(source, target string) error {
	err := os.Rename(source, target)
	if !errors.Is(err, syscall.EXDEV) {
		return err
	}
	// Stage normally shares the filesystem; retain a defensive EXDEV fallback.
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(output, input)
	syncErr := output.Sync()
	closeErr := output.Close()
	if err = errors.Join(copyErr, syncErr, closeErr); err != nil {
		_ = os.Remove(target)
		return err
	}
	if err = os.Remove(source); err != nil {
		_ = os.Remove(target)
		return err
	}
	return nil
}
