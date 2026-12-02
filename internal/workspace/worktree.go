package workspace

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Session worktrees ("--worktree"): a linked git worktree created for one
// session so its changes stay off the checkout the user is working in.

// WorktreeSpec asks for a session worktree.
type WorktreeSpec struct {
	// Repo is a directory inside the source repository.
	Repo string
	// Name labels the worktree; it seeds the default branch and path
	// ("" generates one).
	Name string
	// Branch is checked out in the worktree: an existing local branch is
	// reused, a new one is created from HEAD ("" = "sxh/<name>").
	Branch string
	// Path is where the worktree is created
	// ("" = <BaseDir>/<repo>-<id>/<name>). It must be absolute and must
	// not exist yet, or be an empty directory.
	Path string
	// BaseDir is the daemon-managed parent of default worktree paths.
	BaseDir string
}

// WorktreeResult describes a created worktree.
type WorktreeResult struct {
	Path     string // canonical worktree directory
	Name     string
	Branch   string
	RepoRoot string // top level of the source repository
	// Created reports whether Branch was created (false = it existed).
	Created bool
}

var worktreeNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// CreateSessionWorktree creates a linked worktree. It fails when Repo is
// not inside a usable git repository, the name or branch is not a valid
// ref name, the branch is already checked out elsewhere, or the target
// path exists and is not empty.
func CreateSessionWorktree(ctx context.Context, spec WorktreeSpec) (WorktreeResult, error) {
	g := NewGit(spec.Repo)
	if st := g.State(ctx); !st.IsRepo {
		return WorktreeResult{}, fmt.Errorf("workspace: cannot create a worktree: %s", st.Reason)
	}
	top, err := g.run(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return WorktreeResult{}, err
	}
	name := spec.Name
	if name == "" {
		var b [4]byte
		if _, err := rand.Read(b[:]); err != nil {
			return WorktreeResult{}, err
		}
		name = "wt-" + hex.EncodeToString(b[:])
	}
	if !worktreeNameRE.MatchString(name) || strings.Contains(name, "..") || strings.HasSuffix(name, ".lock") {
		return WorktreeResult{}, fmt.Errorf("workspace: invalid worktree name %q", name)
	}
	branch := spec.Branch
	if branch == "" {
		branch = "sxh/" + name
	}
	if strings.HasPrefix(branch, "-") {
		return WorktreeResult{}, fmt.Errorf("workspace: invalid branch name %q", branch)
	}
	if _, err := g.run(ctx, "check-ref-format", "--branch", branch); err != nil {
		return WorktreeResult{}, fmt.Errorf("workspace: invalid branch name %q", branch)
	}

	path := spec.Path
	if path == "" {
		if spec.BaseDir == "" {
			return WorktreeResult{}, fmt.Errorf("workspace: worktree base directory is not configured")
		}
		path = filepath.Join(spec.BaseDir, filepath.Base(top)+"-"+shortHash(top), name)
	}
	if !filepath.IsAbs(path) {
		return WorktreeResult{}, fmt.Errorf("workspace: worktree path %q must be absolute", path)
	}
	path = filepath.Clean(path)
	if entries, err := os.ReadDir(path); err == nil {
		if len(entries) > 0 {
			return WorktreeResult{}, fmt.Errorf("workspace: worktree path %q already exists and is not empty", path)
		}
	} else if !os.IsNotExist(err) {
		return WorktreeResult{}, fmt.Errorf("workspace: worktree path %q: %w", path, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return WorktreeResult{}, fmt.Errorf("workspace: worktree parent: %w", err)
	}

	res := WorktreeResult{Name: name, Branch: branch, RepoRoot: top}
	args := []string{"worktree", "add"}
	if _, err := g.run(ctx, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
		args = append(args, path, branch)
	} else {
		args = append(args, "-b", branch, path)
		res.Created = true
	}
	if _, err := g.run(ctx, args...); err != nil {
		return WorktreeResult{}, err
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		real = path
	}
	res.Path = real
	return res, nil
}

// RepoKey identifies the repository a directory belongs to, shared by all
// of its linked worktrees: the canonical parent of the common git
// directory. Outside a repository (or when git is unusable) it is the
// canonical directory itself. It keys per-project daemon state such as
// the memory store.
func RepoKey(ctx context.Context, dir string) string {
	canon := dir
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		canon = real
	}
	canon = filepath.Clean(canon)
	g := NewGit(canon)
	common, err := g.run(ctx, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil || common == "" {
		return canon
	}
	if real, err := filepath.EvalSymlinks(common); err == nil {
		common = real
	}
	if filepath.Base(common) == ".git" {
		return filepath.Dir(common)
	}
	return common // bare repository or unusual layout
}

// shortHash is a short stable identifier of a path.
func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:6])
}
