package captainslog

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// LocalGit commits entries to a local git repository. Used when no GitHub token is
// configured; `git push` it to kmesiab/weird-earth later and history is preserved.
type LocalGit struct{ Dir string }

func (l LocalGit) Where() string { return l.Dir }

func (l LocalGit) git(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", l.Dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=weird-earth", "GIT_AUTHOR_EMAIL=weird-earth@localhost",
		"GIT_COMMITTER_NAME=weird-earth", "GIT_COMMITTER_EMAIL=weird-earth@localhost")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out)), nil
}

func (l LocalGit) init(ctx context.Context) error {
	if _, err := os.Stat(filepath.Join(l.Dir, ".git")); err == nil {
		return nil
	}
	if err := os.MkdirAll(l.Dir, 0o755); err != nil {
		return err
	}
	_, err := l.git(ctx, "init", "-q", "-b", "main")
	return err
}

func (l LocalGit) Commit(ctx context.Context, e Entry) (Result, error) {
	if err := l.init(ctx); err != nil {
		return Result{}, err
	}
	md, _ := Paths(e)
	args := []string{"add"}
	for _, f := range Files(e) {
		p := f.Path
		if err := os.MkdirAll(filepath.Join(l.Dir, filepath.Dir(p)), 0o755); err != nil {
			return Result{}, err
		}
		if err := os.WriteFile(filepath.Join(l.Dir, p), f.Content, 0o644); err != nil {
			return Result{}, err
		}
		args = append(args, p)
	}
	if _, err := l.git(ctx, args...); err != nil {
		return Result{}, err
	}
	if _, err := l.git(ctx, "commit", "-q", "-m", "log: "+e.Title); err != nil {
		return Result{}, err
	}
	sha, err := l.git(ctx, "rev-parse", "HEAD")
	return Result{SHA: sha, URL: filepath.Join(l.Dir, md)}, err
}
