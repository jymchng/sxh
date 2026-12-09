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
	"strconv"
	"strings"
	"time"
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
	// Base is the start point of a new branch ("" = HEAD); see
	// ResolveBaseRef.
	Base string
	// SparsePaths, when not empty, checks out only these directories
	// (git sparse-checkout, cone mode): Claude Code's
	// worktree.sparsePaths.
	SparsePaths []string
	// SymlinkDirs are directories of the main repository linked into the
	// new worktree instead of being duplicated: Claude Code's
	// worktree.symlinkDirectories. A directory that is missing in the
	// repository, already present in the worktree, absolute or climbing
	// out ("..") is skipped.
	SymlinkDirs []string
}

// WorktreeResult describes a created worktree.
type WorktreeResult struct {
	Path     string // canonical worktree directory
	Name     string
	Branch   string
	RepoRoot string // top level of the source repository
	// Created reports whether Branch was created (false = it existed).
	Created bool
	// Hook: a WorktreeCreate hook made the worktree (no branch; git
	// knows nothing of it).
	Hook bool
}

var worktreeNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// CreateSessionWorktree creates a linked worktree. It fails when Repo is
// not inside a usable git repository, the name or branch is not a valid
// ref name, the branch is already checked out elsewhere, or the target
// path exists and is not empty.
func CreateSessionWorktree(ctx context.Context, spec WorktreeSpec) (WorktreeResult, error) {
	if h := worktreeHookFrom(ctx); h != nil {
		name := spec.Name
		if name == "" {
			var b [4]byte
			_, _ = rand.Read(b[:])
			name = "wt-" + hex.EncodeToString(b[:])
		}
		path, handled, err := h.CreateWorktree(ctx, spec.Repo, name)
		if err != nil {
			return WorktreeResult{}, err
		}
		if handled {
			return WorktreeResult{Path: path, Name: name, RepoRoot: spec.Repo, Hook: true}, nil
		}
	}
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
	if len(spec.SparsePaths) > 0 {
		args = append(args, "--no-checkout")
	}
	if _, err := g.run(ctx, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
		args = append(args, path, branch)
	} else {
		args = append(args, "-b", branch, path)
		if spec.Base != "" {
			args = append(args, spec.Base)
		}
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
	if len(spec.SparsePaths) > 0 {
		if err := sparseCheckout(ctx, top, real, spec.SparsePaths); err != nil {
			made := ""
			if res.Created {
				made = branch
			}
			_, _ = RemoveWorktree(ctx, top, real, made)
			return WorktreeResult{}, err
		}
	}
	linkDirs(top, real, spec.SymlinkDirs)
	return res, nil
}

// sparseCheckout limits a worktree made with --no-checkout to the cone
// of paths, then checks it out (Claude Code 2.1.337: the repository gets
// extensions.worktreeConfig so the patterns stay the worktree's own).
func sparseCheckout(ctx context.Context, top, wt string, paths []string) error {
	g, w := NewGit(top), NewGit(wt)
	if v, err := g.run(ctx, "config", "--local", "--get", "extensions.worktreeConfig"); err != nil || strings.TrimSpace(v) == "" {
		if _, err := g.run(ctx, "config", "--local", "extensions.worktreeConfig", "true"); err != nil {
			return fmt.Errorf("Failed to configure sparse-checkout: %s", gitMessage(err))
		}
	}
	if _, err := w.run(ctx, append([]string{"sparse-checkout", "set", "--cone", "--"}, paths...)...); err != nil {
		return fmt.Errorf("Failed to configure sparse-checkout: %s", gitMessage(err))
	}
	if _, err := w.run(ctx, "read-tree", "-mu", "HEAD"); err != nil {
		return fmt.Errorf("Failed to checkout sparse worktree: %s", gitMessage(err))
	}
	return nil
}

func gitMessage(err error) string {
	return strings.TrimSpace(strings.TrimPrefix(err.Error(), "workspace: "))
}

// linkDirs links each directory of the main repository top into the
// worktree wt (Claude Code's symlinkDirectories): skipped when the name
// is absolute or climbs out, when the source does not exist, when the
// destination exists or when a folder on its way inside the worktree is
// a symbolic link or missing.
func linkDirs(top, wt string, dirs []string) {
	for _, d := range dirs {
		rel := filepath.Clean(filepath.FromSlash(d))
		if d == "" || filepath.IsAbs(rel) || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		src, dst := filepath.Join(top, rel), filepath.Join(wt, rel)
		if _, err := os.Lstat(src); err != nil {
			continue
		}
		if _, err := os.Lstat(dst); err == nil {
			continue
		}
		safe := true
		for p := filepath.Dir(dst); p != wt && strings.HasPrefix(p, wt+string(filepath.Separator)); p = filepath.Dir(p) {
			if fi, err := os.Lstat(p); err != nil || fi.Mode()&os.ModeSymlink != 0 {
				safe = false
				break
			}
		}
		if safe {
			_ = os.Symlink(src, dst)
		}
	}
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

// ---- worktrees that a session moves into (EnterWorktree, isolated
// subagents) ----

// TopLevel returns the top level of the work tree that dir is in.
func TopLevel(ctx context.Context, dir string) (string, error) {
	g := NewGit(dir)
	if st := g.State(ctx); !st.IsRepo {
		return "", fmt.Errorf("workspace: %s", st.Reason)
	}
	top, err := g.run(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(top); err == nil {
		top = real
	}
	return top, nil
}

// HeadCommit returns the commit checked out in dir ("" when unknown).
func HeadCommit(ctx context.Context, dir string) string {
	out, err := NewGit(dir).run(ctx, "rev-parse", "--verify", "--quiet", "HEAD")
	if err != nil {
		return ""
	}
	return out
}

// WorktreeChanges counts the work a worktree holds: uncommitted files
// (git status, untracked included) and commits on its HEAD that base
// lacks (base "" counts none). An error means the state is unknown.
func WorktreeChanges(ctx context.Context, dir, base string) (files, commits int, err error) {
	g := NewGit(dir)
	out, err := g.run(ctx, "status", "--porcelain=v1", "--untracked-files=all")
	if err != nil {
		return 0, 0, err
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) != "" {
			files++
		}
	}
	if base == "" {
		return files, 0, nil
	}
	n, err := g.run(ctx, "rev-list", "--count", base+"..HEAD")
	if err != nil {
		return files, 0, err
	}
	if _, err := fmt.Sscanf(n, "%d", &commits); err != nil {
		return files, 0, fmt.Errorf("workspace: rev-list count %q", n)
	}
	return files, commits, nil
}

// WorktreeIdle reports whether the worktree at dir holds no work: no
// uncommitted or untracked file, and no commit that only its own branch
// holds (every commit of HEAD is on another branch, a remote branch or a
// tag). An error counts as work.
func WorktreeIdle(ctx context.Context, dir, branch string) bool {
	g := NewGit(dir)
	out, err := g.run(ctx, "status", "--porcelain=v1", "--untracked-files=all")
	if err != nil || strings.TrimSpace(out) != "" {
		return false
	}
	args := []string{"rev-list", "--count", "HEAD", "--not"}
	if b := strings.TrimPrefix(branch, "refs/heads/"); b != "" {
		// Git before 2.56 matches --exclude against the full ref name;
		// 2.56 matches the name --branches gives (without refs/heads/).
		// Both forms, so the worktree's own branch never counts as
		// holding its work.
		args = append(args, "--exclude=refs/heads/"+b, "--exclude="+b)
	}
	args = append(args, "--branches", "--remotes", "--tags")
	n, err := g.run(ctx, args...)
	return err == nil && strings.TrimSpace(n) == "0"
}

// FindWorktree reports the registered worktree of the repository that
// dir belongs to whose directory is path (symlinks resolved), with its
// branch. ok is false when git does not list it.
func FindWorktree(ctx context.Context, dir, path string) (info WorktreeInfo, ok bool, err error) {
	list, err := NewGit(dir).WorktreeList(ctx)
	if err != nil {
		return WorktreeInfo{}, false, err
	}
	want := filepath.Clean(path)
	if real, err := filepath.EvalSymlinks(want); err == nil {
		want = real
	}
	for _, w := range list {
		p := filepath.Clean(w.Path)
		if real, err := filepath.EvalSymlinks(p); err == nil {
			p = real
		}
		if p == want {
			w.Path = p
			return w, true, nil
		}
	}
	return WorktreeInfo{}, false, nil
}

// RemoveWorktree removes the linked worktree at path from the repository
// that repo is in, then deletes branch ("" = none) when git agrees
// (git branch -D; a failure to delete the branch is reported in
// branchErr, not err). branch must not start with "-".
func RemoveWorktree(ctx context.Context, repo, path, branch string) (branchErr, err error) {
	if h := worktreeHookFrom(ctx); h != nil {
		if handled, err := h.RemoveWorktree(ctx, repo, path); handled || err != nil {
			return nil, err
		}
	}
	g := NewGit(repo)
	if err := g.WorktreeRemove(ctx, path); err != nil {
		return nil, err
	}
	if branch == "" {
		return nil, nil
	}
	_, branchErr = g.run(ctx, "branch", "-D", branch)
	return branchErr, nil
}

// GitCommonDir returns the absolute common git directory of the
// repository that dir is in (shared by its linked worktrees).
func GitCommonDir(ctx context.Context, dir string) (string, error) {
	return NewGit(dir).run(ctx, "rev-parse", "--path-format=absolute", "--git-common-dir")
}

// Base ref modes of worktree.base_ref (Claude Code's worktree.baseRef).
const (
	BaseRefFresh = "fresh"
	BaseRefHead  = "head"
)

const (
	freshMaxAge      = 24 * time.Hour
	freshFetchTimout = 5 * time.Second
)

// ResolveBaseRef returns the start point of a new worktree branch. "head"
// (and any unknown mode) returns "": branch from the local HEAD. "fresh"
// (Claude Code's default) returns origin/<default branch> when that ref
// exists and is at most a day old, else fetches it first (5 s limit); it
// falls back to "" (HEAD) when there is no origin or the fetch fails.
func ResolveBaseRef(ctx context.Context, repo, mode string) string {
	if mode == BaseRefHead {
		return ""
	}
	g := NewGit(repo)
	sym, err := g.run(ctx, "symbolic-ref", "--short", "refs/remotes/origin/HEAD")
	if err != nil || !strings.HasPrefix(sym, "origin/") {
		return ""
	}
	ref := sym
	branch := strings.TrimPrefix(sym, "origin/")
	if ts, err := g.run(ctx, "log", "-1", "--format=%ct", "refs/remotes/"+ref); err == nil {
		if sec, err := strconv.ParseInt(strings.TrimSpace(ts), 10, 64); err == nil && time.Since(time.Unix(sec, 0)) <= freshMaxAge {
			return ref
		}
	}
	fctx, cancel := context.WithTimeout(ctx, freshFetchTimout)
	defer cancel()
	if _, err := g.run(fctx, "fetch", "--quiet", "origin", branch); err != nil {
		return ""
	}
	if _, err := g.run(ctx, "rev-parse", "--verify", "--quiet", "refs/remotes/"+ref); err != nil {
		return ""
	}
	return ref
}
