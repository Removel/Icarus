package docstore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

var rootMutexes sync.Map

// privateDir refuses symlinks into filesystems outside the managed root.
func (s *LocalGitStore) privateDir(child string) (string, error) {
	dir := s.cfg.RootDir
	for _, part := range []string{".icarus-mem", child} {
		if part == "" {
			continue
		}
		dir = filepath.Join(dir, part)
		if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return "", err
		}
		info, err := os.Lstat(dir)
		if err != nil {
			return "", err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("unsafe private directory")
		}
	}
	return dir, nil
}

// acquire holds both locks until the returned function is called.
func (s *LocalGitStore) acquire(ctx context.Context) (func() error, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for !s.mutex.TryLock() {
		if err := waitForLock(ctx); err != nil {
			return nil, err
		}
	}
	dir, err := s.privateDir("")
	if err != nil {
		s.mutex.Unlock()
		return nil, err
	}
	// O_NOFOLLOW keeps a malicious lock symlink from targeting another file.
	fd, err := syscall.Open(filepath.Join(dir, "ingest.lock"), syscall.O_CREAT|syscall.O_RDWR|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0600)
	if err != nil {
		s.mutex.Unlock()
		return nil, err
	}
	file := os.NewFile(uintptr(fd), "ingest.lock")
	for {
		err = syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			break
		}
		if err = waitForLock(ctx); err != nil {
			break
		}
	}
	if err != nil {
		_ = file.Close()
		s.mutex.Unlock()
		return nil, err
	}
	return func() error {
		err := syscall.Flock(fd, syscall.LOCK_UN)
		err = errors.Join(err, file.Close())
		s.mutex.Unlock()
		return err
	}, nil
}

func waitForLock(ctx context.Context) error {
	timer := time.NewTimer(10 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
