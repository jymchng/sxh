package workspace

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// Git wraps read and write access to a git repository inside the
// workspace. Operations are cancellable, time-bounded and never block an
// actor: they run in the caller's goroutine with a deadline.
type Git struct {
	root    string
	ws      *Workspace // when set, git runs in its current root
	timeout time.Duration
}

// NewGit returns a git wrapper bound to the workspace root.
func NewGit(root string) *Git {
	return &Git{root: root, timeout: 30 * time.Second}
}

// NewGitFor returns a git wrapper that follows the workspace's primary
// root, also after Workspace.Rebase.
func NewGitFor(ws *Workspace) *Git {
	return &Git{ws: ws, timeout: 30 * time.Second}
}

// dir is the directory git runs in.
func (g *Git) dir() string {
	if g.ws != nil {
		return g.ws.Root()
	}
	return g.root
}

// run executes git with arguments, returning trimmed stdout.
func (g *Git) run(ctx context.Context, args ...string) (string, error) {
	tctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, "git", args...)
	cmd.Dir = g.dir()
	cmd.Env = cleanGitEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		if tctx.Err() != nil {
			return "", fmt.Errorf("git %s: timed out: %w", strings.Join(args, " "), tctx.Err())
		}
		return "", fmt.Errorf("git %s: %s: %w", strings.Join(args, " "), strings.TrimSpace(string(out)), err)
	}
	return strings.TrimSpace(string(out)), nil
}

func cleanGitEnv() []string {
	return []string{
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_TERMINAL_PROMPT=0", "HOME=", "PATH=/usr/bin:/bin:/usr/local/bin",
	}
}

// IsRepo reports whether the workspace root is inside a git repository.
func (g *Git) IsRepo(ctx context.Context) bool {
	_, err := g.run(ctx, "rev-parse", "--is-inside-work-tree")
	return err == nil
}

// CurrentBranch returns the checked-out branch ("" when detached).
func (g *Git) CurrentBranch(ctx context.Context) (string, error) {
	out, err := g.run(ctx, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", err
	}
	return out, nil
}

// Status returns porcelain status output.
func (g *Git) Status(ctx context.Context) (string, error) {
	return g.run(ctx, "status", "--porcelain=v1")
}

// Diff returns the unstaged diff (against the index).
func (g *Git) Diff(ctx context.Context) (string, error) {
	return g.run(ctx, "diff", "--stat") // stat keeps outputs bounded
}

// CommitMeta describes HEAD.
type CommitMeta struct {
	Hash    string `json:"hash"`
	Author  string `json:"author"`
	Date    string `json:"date"`
	Subject string `json:"subject"`
}

// Head returns HEAD commit metadata.
func (g *Git) Head(ctx context.Context) (*CommitMeta, error) {
	out, err := g.run(ctx, "log", "-1", "--format=%H%n%an%n%aI%n%s")
	if err != nil {
		return nil, err
	}
	parts := strings.SplitN(out, "\n", 4)
	if len(parts) != 4 {
		return nil, fmt.Errorf("git: unexpected log output %q", out)
	}
	return &CommitMeta{Hash: parts[0], Author: parts[1], Date: parts[2], Subject: parts[3]}, nil
}

// Add stages paths (or all modifications when paths is empty).
func (g *Git) Add(ctx context.Context, paths ...string) error {
	args := append([]string{"add", "--"}, paths...)
	if len(paths) == 0 {
		args = []string{"add", "-A", "--"}
	}
	_, err := g.run(ctx, args...)
	return err
}

// Commit creates a commit with the given message.
func (g *Git) Commit(ctx context.Context, message string) (string, error) {
	out, err := g.run(ctx, "commit", "-m", message)
	if err != nil {
		return "", err
	}
	return out, nil
}

// WorktreeInfo describes one linked worktree.
type WorktreeInfo struct {
	Path   string `json:"path"`
	Branch string `json:"branch"`
	Head   string `json:"head"`
}

// WorktreeAdd creates a linked worktree at <root>/../.sxh-worktrees/<name>
// is NOT used: callers pass an explicit path inside their managed area,
// keeping ownership explicit.
func (g *Git) WorktreeAdd(ctx context.Context, path, branch string) error {
	args := []string{"worktree", "add"}
	if branch != "" {
		args = append(args, "-b", branch)
	}
	args = append(args, path)
	_, err := g.run(ctx, args...)
	return err
}

// WorktreeRemove detaches and deletes a linked worktree. A worktree
// with a disk or folder mounted inside it is left whole
// (ErrWorktreeMount, Claude Code 2.1.352): `git worktree remove
// --force` would delete the files of what is mounted before failing on
// the mount point.
func (g *Git) WorktreeRemove(ctx context.Context, path string) error {
	if MountedInside(path) {
		return ErrWorktreeMount
	}
	_, err := g.run(ctx, "worktree", "remove", "--force", path)
	return err
}

// WorktreeList lists linked worktrees (porcelain v1 rows).
func (g *Git) WorktreeList(ctx context.Context) ([]WorktreeInfo, error) {
	out, err := g.run(ctx, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var infos []WorktreeInfo
	var cur WorktreeInfo
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			if cur.Path != "" {
				infos = append(infos, cur)
			}
			cur = WorktreeInfo{Path: strings.TrimPrefix(line, "worktree ")}
		case strings.HasPrefix(line, "HEAD "):
			cur.Head = strings.TrimPrefix(line, "HEAD ")
		case strings.HasPrefix(line, "branch "):
			cur.Branch = strings.TrimPrefix(strings.TrimPrefix(line, "branch "), "refs/heads/")
		}
	}
	if cur.Path != "" {
		infos = append(infos, cur)
	}
	return infos, nil
}
