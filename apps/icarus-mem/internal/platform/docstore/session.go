package docstore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type localCommitSession struct {
	store      *LocalGitStore
	saved      SavedDocument
	parent     string
	release    func() error
	mutex      sync.Mutex
	closed     bool
	rolledBack bool
	headMoved  bool
	closeErr   error
}

func (c *localCommitSession) Saved() SavedDocument { return c.saved }

func (c *localCommitSession) Rollback(ctx context.Context) error {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if c.rolledBack {
		return nil
	}
	if c.closed {
		return storeError("rollback after session close", nil)
	}
	if err := ctx.Err(); err != nil {
		return storeError("rollback canceled", err)
	}
	head, err := c.store.currentHead(ctx)
	if err != nil {
		return storeError("read rollback revision", err)
	}
	expected := c.saved.DocumentRevision
	if c.headMoved {
		expected = c.parent
	}
	if head != expected {
		return storeError("repository HEAD changed before rollback", nil)
	}
	cleanCtx := context.WithoutCancel(ctx)
	if !c.headMoved {
		// Compare-and-swap the ref independently of the index. Remember this
		// phase so index/filesystem failures can be resumed on the same session.
		args := []string{"update-ref", "HEAD", c.parent, c.saved.DocumentRevision}
		if c.parent == "" {
			args = []string{"update-ref", "-d", "HEAD", c.saved.DocumentRevision}
		}
		if _, err := c.store.git(cleanCtx, args...); err != nil {
			current, readErr := c.store.currentHead(cleanCtx)
			if current == c.parent && readErr == nil {
				c.headMoved = true
			}
			return storeError("restore parent revision", err)
		}
		c.headMoved = true
	}
	if c.parent == "" {
		if _, err := c.store.git(cleanCtx, "rm", "--cached", "--force", "--ignore-unmatch", "--", c.saved.DocumentPath); err != nil {
			return storeError("restore root document index", err)
		}
	} else {
		// Path-scoped compensation preserves all unrelated staged/worktree edits.
		if _, err := c.store.git(cleanCtx, "reset", c.parent, "--", c.saved.DocumentPath); err != nil {
			return storeError("restore document index", err)
		}
	}
	target := filepath.Join(c.store.cfg.RootDir, filepath.FromSlash(c.saved.DocumentPath))
	if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
		return storeError("remove rolled back document", err)
	}
	c.store.removeEmptyParents(filepath.Dir(target))
	c.rolledBack = true
	return nil
}

func (c *localCommitSession) Close() error {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if !c.closed {
		c.closed = true
		c.closeErr = c.release()
	}
	return c.closeErr
}

func (s *LocalGitStore) removeEmptyParents(dir string) {
	for dir != s.cfg.RootDir && dir != filepath.Join(s.cfg.RootDir, "raw") {
		if err := os.Remove(dir); err != nil {
			return
		}
		dir = filepath.Dir(dir)
	}
}

type localBatchCommitSession struct {
	store      *LocalGitStore
	saved      []SavedDocument
	parent     string
	release    func() error
	mutex      sync.Mutex
	closed     bool
	rolledBack bool
	headMoved  bool
	closeErr   error
}

func (c *localBatchCommitSession) Saved() []SavedDocument {
	out := make([]SavedDocument, len(c.saved))
	copy(out, c.saved)
	return out
}

func (c *localBatchCommitSession) Rollback(ctx context.Context) error {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if c.rolledBack {
		return nil
	}
	if c.closed {
		return storeError("rollback after session close", nil)
	}
	if err := ctx.Err(); err != nil {
		return storeError("rollback canceled", err)
	}
	if len(c.saved) == 0 {
		c.rolledBack = true
		return nil
	}
	head, err := c.store.currentHead(ctx)
	if err != nil {
		return storeError("read rollback revision", err)
	}
	expected := c.saved[0].DocumentRevision
	if c.headMoved {
		expected = c.parent
	}
	if head != expected {
		return storeError("repository HEAD changed before rollback", nil)
	}
	cleanCtx := context.WithoutCancel(ctx)
	if !c.headMoved {
		args := []string{"update-ref", "HEAD", c.parent, c.saved[0].DocumentRevision}
		if c.parent == "" {
			args = []string{"update-ref", "-d", "HEAD", c.saved[0].DocumentRevision}
		}
		if _, err := c.store.git(cleanCtx, args...); err != nil {
			current, readErr := c.store.currentHead(cleanCtx)
			if current == c.parent && readErr == nil {
				c.headMoved = true
			}
			return storeError("restore parent revision", err)
		}
		c.headMoved = true
	}
	rels := make([]string, len(c.saved))
	for i, item := range c.saved {
		rels[i] = item.DocumentPath
	}
	if c.parent == "" {
		args := append([]string{"rm", "--cached", "--force", "--ignore-unmatch", "--"}, rels...)
		if _, err := c.store.git(cleanCtx, args...); err != nil {
			return storeError("restore root document index", err)
		}
	} else {
		args := append([]string{"reset", c.parent, "--"}, rels...)
		if _, err := c.store.git(cleanCtx, args...); err != nil {
			return storeError("restore document index", err)
		}
	}
	for _, rel := range rels {
		target := filepath.Join(c.store.cfg.RootDir, filepath.FromSlash(rel))
		if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
			return storeError("remove rolled back document", err)
		}
		c.store.removeEmptyParents(filepath.Dir(target))
	}
	c.rolledBack = true
	return nil
}

func (c *localBatchCommitSession) Close() error {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if !c.closed {
		c.closed = true
		c.closeErr = c.release()
	}
	return c.closeErr
}

type localDeleteSession struct {
	store      *LocalGitStore
	deleted    []string
	revision   string
	parent     string
	release    func() error
	mutex      sync.Mutex
	committed  bool
	closed     bool
	rolledBack bool
	headMoved  bool
	closeErr   error
}

func (c *localDeleteSession) DeletedPaths() []string {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	out := make([]string, len(c.deleted))
	copy(out, c.deleted)
	return out
}

func (c *localDeleteSession) Revision() string {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return c.revision
}

func (c *localDeleteSession) Commit(ctx context.Context, paths []string) (retErr error) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if c.closed {
		return storeError("commit delete after session close", nil)
	}
	if c.committed {
		return storeError("delete session already committed", nil)
	}
	if err := ctx.Err(); err != nil {
		return storeError("delete commit canceled", err)
	}

	unique := make([]string, 0, len(paths))
	seen := make(map[string]bool, len(paths))
	for _, raw := range paths {
		rel, err := NormalizePath(raw)
		if err != nil {
			return err
		}
		if !seen[rel] {
			seen[rel] = true
			unique = append(unique, rel)
		}
	}
	if len(unique) == 0 {
		c.committed = true
		return nil
	}

	repoExists, err := c.store.validateExistingRepo(ctx)
	if err != nil {
		return storeError("validate repository", err)
	}
	if !repoExists {
		c.committed = true
		return nil
	}

	parent, err := c.store.currentHead(ctx)
	if err != nil {
		return storeError("read parent revision", err)
	}
	if parent == "" {
		c.committed = true
		return nil
	}

	lsArgs := append([]string{"ls-files", "-z", "--"}, unique...)
	lsOut, err := c.store.git(ctx, lsArgs...)
	if err != nil {
		return storeError("list tracked documents", err)
	}
	var tracked []string
	for _, part := range strings.Split(lsOut, "\x00") {
		if part != "" {
			tracked = append(tracked, part)
		}
	}
	if len(tracked) == 0 {
		c.committed = true
		return nil
	}

	// 拒绝针对已存在未提交修改（暂存或工作区变更）的目标路径，避免失败补偿时覆盖原有编辑。
	statusArgs := append([]string{"status", "--porcelain", "-z", "--"}, tracked...)
	statusOut, err := c.store.git(ctx, statusArgs...)
	if err != nil {
		return storeError("check target document status", err)
	}
	if statusOut != "" {
		return storeError("target documents have uncommitted changes", nil)
	}

	c.parent = parent
	c.deleted = tracked
	rmAttempted := false
	commitAttempted := false
	defer func() {
		if retErr == nil {
			return
		}
		cleanCtx := context.WithoutCancel(ctx)
		compFailed := false
		if commitAttempted {
			head, headErr := c.store.currentHead(cleanCtx)
			if headErr != nil {
				compFailed = true
				retErr = errors.Join(retErr, compensationError(headErr))
			} else if head != parent {
				actualParent, parentErr := c.store.git(cleanCtx, "rev-parse", "HEAD~1")
				if parentErr != nil || actualParent != parent {
					c.revision = head
					compFailed = true
					retErr = errors.Join(retErr, compensationError(storeError("HEAD changed during failed delete commit", parentErr)))
				} else if _, refErr := c.store.git(cleanCtx, "update-ref", "HEAD", parent, head); refErr != nil {
					c.revision = head
					compFailed = true
					retErr = errors.Join(retErr, compensationError(refErr))
				}
			}
		}
		if rmAttempted && !compFailed {
			restoreArgs := append([]string{"checkout", parent, "--"}, tracked...)
			if _, restoreErr := c.store.git(cleanCtx, restoreArgs...); restoreErr != nil {
				compFailed = true
				retErr = errors.Join(retErr, compensationError(restoreErr))
			}
		}
		if !compFailed {
			c.parent = ""
			c.deleted = nil
		}
	}()

	if err := ctx.Err(); err != nil {
		return storeError("delete commit canceled", err)
	}
	cleanCtx := context.WithoutCancel(ctx)
	rmAttempted = true
	rmArgs := append([]string{"rm", "--ignore-unmatch", "--"}, tracked...)
	if _, err := c.store.git(cleanCtx, rmArgs...); err != nil {
		return storeError("remove documents from Git", err)
	}
	if err := ctx.Err(); err != nil {
		return storeError("delete commit canceled", err)
	}
	commitAttempted = true
	commitArgs := append([]string{"commit", "--only", "-m", "knowledge: delete batch", "--"}, tracked...)
	if _, err := c.store.git(cleanCtx, commitArgs...); err != nil {
		return storeError("commit deleted documents", err)
	}
	if err := ctx.Err(); err != nil {
		return storeError("delete commit canceled", err)
	}
	revision, err := c.store.git(cleanCtx, "rev-parse", "HEAD")
	if err != nil {
		return storeError("read delete revision", err)
	}
	for _, rel := range tracked {
		target := filepath.Join(c.store.cfg.RootDir, filepath.FromSlash(rel))
		c.store.removeEmptyParents(filepath.Dir(target))
	}
	c.parent = parent
	c.revision = revision
	c.deleted = tracked
	c.committed = true
	return nil
}

func (c *localDeleteSession) Rollback(ctx context.Context) error {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if c.rolledBack {
		return nil
	}
	if c.closed {
		return storeError("rollback after session close", nil)
	}
	if len(c.deleted) == 0 || c.revision == "" {
		c.rolledBack = true
		return nil
	}
	if err := ctx.Err(); err != nil {
		return storeError("rollback canceled", err)
	}
	head, err := c.store.currentHead(ctx)
	if err != nil {
		return storeError("read rollback revision", err)
	}
	expected := c.revision
	if c.headMoved {
		expected = c.parent
	}
	if head != expected {
		return storeError("repository HEAD changed before rollback", nil)
	}
	cleanCtx := context.WithoutCancel(ctx)
	if !c.headMoved {
		if _, err := c.store.git(cleanCtx, "update-ref", "HEAD", c.parent, c.revision); err != nil {
			current, readErr := c.store.currentHead(cleanCtx)
			if current == c.parent && readErr == nil {
				c.headMoved = true
			}
			return storeError("restore parent revision", err)
		}
		c.headMoved = true
	}
	restoreArgs := append([]string{"checkout", c.parent, "--"}, c.deleted...)
	if _, err := c.store.git(cleanCtx, restoreArgs...); err != nil {
		return storeError("restore deleted documents", err)
	}
	c.rolledBack = true
	return nil
}

func (c *localDeleteSession) Close() error {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if !c.closed {
		c.closed = true
		c.closeErr = c.release()
	}
	return c.closeErr
}
