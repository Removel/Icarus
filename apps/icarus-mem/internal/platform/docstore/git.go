package docstore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func (s *LocalGitStore) git(ctx context.Context, args ...string) (string, error) {
	command := []string{"--literal-pathspecs", "-C", s.cfg.RootDir, "-c", "commit.gpgsign=false"}
	if args[0] != "init" {
		command = append(command, "--git-dir="+filepath.Join(s.cfg.RootDir, ".git"), "--work-tree="+s.cfg.RootDir)
	}
	command = append(command, args...)
	timeout := s.cfg.GitCommandTimeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", command...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 100 * time.Millisecond
	// Do not inherit a caller's repository/index overrides or signing identity.
	for _, env := range os.Environ() {
		key, _, _ := strings.Cut(env, "=")
		if strings.HasPrefix(key, "GIT_") {
			continue
		}
		cmd.Env = append(cmd.Env, env)
	}
	cmd.Env = append(cmd.Env, "GIT_AUTHOR_NAME="+s.cfg.GitAuthorName, "GIT_AUTHOR_EMAIL="+s.cfg.GitAuthorEmail, "GIT_COMMITTER_NAME="+s.cfg.GitAuthorName, "GIT_COMMITTER_EMAIL="+s.cfg.GitAuthorEmail, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0")
	// Remember pre-existing Git lock files; never remove another writer's lock.
	lockPattern := filepath.Join(s.cfg.RootDir, ".git", "*.lock")
	oldLocks, _ := filepath.Glob(lockPattern)
	output, err := cmd.CombinedOutput()
	if errors.Is(err, exec.ErrWaitDelay) && cmd.Process != nil {
		// Git may exit while a forked hook child still owns stdout/stderr.
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	if ctx.Err() != nil {
		locks, _ := filepath.Glob(lockPattern)
		for _, lock := range locks {
			existed := false
			for _, old := range oldLocks {
				if lock == old {
					existed = true
					break
				}
			}
			if !existed {
				_ = os.Remove(lock)
			}
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			err = errors.Join(err, ctx.Err())
		}
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(string(output)))
	}
	return strings.TrimSpace(string(output)), nil
}

func (s *LocalGitStore) validateExistingRepo(ctx context.Context) (bool, error) {
	gitDir := filepath.Join(s.cfg.RootDir, ".git")
	info, err := os.Lstat(gitDir)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return false, fmt.Errorf("unsupported Git directory")
	}
	if bare, err := s.git(ctx, "config", "--bool", "--get", "core.bare"); err != nil || bare == "true" {
		return false, fmt.Errorf("unsupported bare repository: %w", err)
	}
	worktree, err := s.git(ctx, "config", "--get", "core.worktree")
	if err == nil {
		if !filepath.IsAbs(worktree) {
			worktree = filepath.Join(gitDir, worktree)
		}
		resolved, err := filepath.EvalSymlinks(worktree)
		if err != nil || resolved != s.cfg.RootDir {
			return false, fmt.Errorf("unsupported redirected worktree")
		}
	} else {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			return false, err
		}
	}
	return true, nil
}

func (s *LocalGitStore) initialize(ctx context.Context, undo *func() error) (retErr error) {
	gitDir := filepath.Join(s.cfg.RootDir, ".git")
	exists, err := s.validateExistingRepo(ctx)
	if err != nil {
		return err
	}
	if !exists {
		if _, err = s.git(ctx, "init"); err != nil {
			return err
		}
		if _, err = s.validateExistingRepo(ctx); err != nil {
			return err
		}
	}
	// Private upload files must remain ignored even when a failed attempt
	// restores the owner's original .gitignore.
	excludePath := filepath.Join(gitDir, "info", "exclude")
	excludes, err := os.ReadFile(excludePath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if !strings.Contains("\n"+string(excludes), "\n.icarus-mem/\n") {
		if err := os.MkdirAll(filepath.Dir(excludePath), 0700); err != nil {
			return err
		}
		if err := os.WriteFile(excludePath, append(excludes, []byte("\n.icarus-mem/\n")...), 0600); err != nil {
			return err
		}
	}
	for _, rel := range []string{".gitignore", "index.md", "raw"} {
		info, err := os.Lstat(filepath.Join(s.cfg.RootDir, rel))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err == nil && (info.Mode()&os.ModeSymlink != 0 || (rel == "raw") != info.IsDir()) {
			return fmt.Errorf("unsafe repository control path")
		}
	}
	// A failed baseline commit must restore both control files and the index,
	// including any entries that were already staged by the repository owner.
	type originalFile struct {
		name    string
		data    []byte
		mode    os.FileMode
		existed bool
	}
	var originals []originalFile
	for _, rel := range []string{".gitignore", "index.md", ".git/index"} {
		name := filepath.Join(s.cfg.RootDir, filepath.FromSlash(rel))
		info, err := os.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			originals = append(originals, originalFile{name: name})
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("unsafe repository control file")
		}
		data, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		originals = append(originals, originalFile{name: name, data: data, mode: info.Mode().Perm(), existed: true})
	}
	_, rawErr := os.Stat(filepath.Join(s.cfg.RootDir, "raw"))
	*undo = func() error {
		var restoreErr error
		for _, original := range originals {
			var err error
			if original.existed {
				err = os.WriteFile(original.name, original.data, original.mode)
			} else {
				err = os.Remove(original.name)
				if errors.Is(err, os.ErrNotExist) {
					err = nil
				}
			}
			restoreErr = errors.Join(restoreErr, err)
		}
		if errors.Is(rawErr, os.ErrNotExist) {
			if err := os.Remove(filepath.Join(s.cfg.RootDir, "raw")); err != nil && !errors.Is(err, os.ErrNotExist) {
				restoreErr = errors.Join(restoreErr, err)
			}
		}
		return restoreErr
	}
	ignorePath := filepath.Join(s.cfg.RootDir, ".gitignore")
	ignore, err := os.ReadFile(ignorePath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	found := false
	for _, line := range strings.Split(string(ignore), "\n") {
		if strings.TrimSpace(line) == ".icarus-mem/" {
			found = true
		}
	}
	if !found {
		if len(ignore) > 0 && ignore[len(ignore)-1] != '\n' {
			ignore = append(ignore, '\n')
		}
		ignore = append(ignore, []byte(".icarus-mem/\n")...)
		if err := os.WriteFile(ignorePath, ignore, 0600); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Join(s.cfg.RootDir, "raw"), 0700); err != nil {
		return err
	}
	indexPath := filepath.Join(s.cfg.RootDir, "index.md")
	if _, err := os.Stat(indexPath); errors.Is(err, os.ErrNotExist) {
		if err := os.WriteFile(indexPath, []byte("# Wiki Index\n\n## Domains\n"), 0600); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if _, err := s.git(ctx, "rev-parse", "--verify", "HEAD"); err != nil {
		// Only an unborn branch may be initialized; a corrupt HEAD is not empty.
		if _, err := s.git(ctx, "symbolic-ref", "HEAD"); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := s.git(context.WithoutCancel(ctx), "add", "--", ".gitignore", "index.md"); err != nil {
			return err
		}
		// Do not kill Git between updating the baseline ref and returning status.
		if err := ctx.Err(); err != nil {
			return err
		}
		commitCtx := context.WithoutCancel(ctx)
		if _, err := s.git(commitCtx, "commit", "--only", "-m", "wiki: initialize repository", "--", ".gitignore", "index.md"); err != nil {
			// A failing post-commit process may leave a complete baseline behind.
			if _, headErr := s.git(commitCtx, "rev-parse", "--verify", "HEAD"); headErr != nil {
				return err
			}
		}
		// Retain a successfully created baseline, including its control files.
		*undo = nil
	}
	return nil
}

func (s *LocalGitStore) currentHead(ctx context.Context) (string, error) {
	head, err := s.git(ctx, "rev-parse", "--verify", "HEAD")
	if err == nil {
		return head, nil
	}
	ref, refErr := s.git(ctx, "symbolic-ref", "--quiet", "HEAD")
	if refErr != nil {
		return "", errors.Join(err, refErr)
	}
	_, missingErr := s.git(ctx, "show-ref", "--verify", "--quiet", ref)
	var exit *exec.ExitError
	if errors.As(missingErr, &exit) && exit.ExitCode() == 1 {
		return "", nil
	}
	return "", errors.Join(err, missingErr)
}
