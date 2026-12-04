package docstore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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
