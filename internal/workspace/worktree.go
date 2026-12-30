package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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
	// ResolveBaseRef. BaseErr is why the start point could not be
	// resolved: a new branch is then not created and the error returned.
	Base    string
	BaseErr error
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
	// Reuse: when the default path (Path "", under BaseDir) already
	// holds a worktree of this repository on the expected branch, use
	// it instead of failing (Claude Code 2.1.358: a second
	// `--worktree <name>` runs in the worktree of the first). Never
	// with an explicit Path, a directory git does not list as a
	// worktree of this repository, or a worktree on another branch.
	Reuse bool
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
	// Reused: the worktree existed (WorktreeSpec.Reuse): nothing was
	// created, and a caller that fails later must not remove it. Base
	// is then the commit it shares with the repository's HEAD, so that
	// the commits of earlier sessions still count as its work.
	Reused bool
	Base   string
}

// RedirectedWorktreePrefix opens the refusal of a hook's folder that git
// resolves to another working tree.
const RedirectedWorktreePrefix = "Refusing to use "

// hookWorktreeIsItsOwn refuses a folder a WorktreeCreate hook named when
// git, run there, works on another working tree: a plain folder inside a
// checkout, or a core.worktree redirect. Commands of the session or the
// agent would then write to that other tree. Claude Code 2.1.358 (live,
// auto-worktree-base/hooks: a hook that makes <repo>/hooked with mkdir).
// A folder git knows nothing of is taken (a hook for another VCS).
func hookWorktreeIsItsOwn(ctx context.Context, path string) error {
	top, err := NewGit(path).run(ctx, "rev-parse", "--show-toplevel")
	if err != nil || strings.TrimSpace(top) == "" {
		return nil
	}
	top = strings.TrimSpace(top)
	a, b := top, path
	if r, err := filepath.EvalSymlinks(a); err == nil {
		a = r
	}
	if r, err := filepath.EvalSymlinks(b); err == nil {
		b = r
	}
	if filepath.Clean(a) == filepath.Clean(b) {
		return nil
	}
	return fmt.Errorf(RedirectedWorktreePrefix+"%s as an isolation worktree: git resolves its working tree to %s (a core.worktree redirect, or a checkout discovered above it), so commands run there would write outside the worktree. Remove the redirect, restore the worktree's own .git, or recreate the worktree, then retry.", path, top)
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
			name = WorktreeSlug()
		}
		path, handled, err := h.CreateWorktree(ctx, spec.Repo, name)
		if err != nil {
			return WorktreeResult{}, err
		}
		if handled {
			if err := hookWorktreeIsItsOwn(ctx, path); err != nil {
				return WorktreeResult{}, err
			}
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
		name = WorktreeSlug()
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
		path = filepath.Join(LaunchWorktreesDir(spec.BaseDir, top), name)
	}
	if !filepath.IsAbs(path) {
		return WorktreeResult{}, fmt.Errorf("workspace: worktree path %q must be absolute", path)
	}
	path = filepath.Clean(path)
	if entries, err := os.ReadDir(path); err == nil {
		if len(entries) > 0 && spec.Reuse && spec.Path == "" {
			return reuseWorktree(ctx, g, top, path, name, branch)
		}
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
		if spec.BaseErr != nil {
			return WorktreeResult{}, spec.BaseErr
		}
		if spec.Base == "" && !HasCommits(ctx, top) {
			// Claude Code makes no worktree in a repository with no
			// commits (git would make one on an orphan branch).
			return WorktreeResult{}, ErrNoCommits
		}
		if spec.Base != "" {
			// A branch made from the remote's does not follow it (Claude
			// Code 2.1.358, live: `git rev-parse --abbrev-ref @{u}` in a
			// new worktree says "no upstream configured";
			// auto-worktree-base).
			args = append(args, "--no-track")
		}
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

// reuseWorktree returns the worktree at path, which sxh made under its
// own base directory for the same name, when git lists it as a worktree
// of this repository with branch checked out. Anything else is refused:
// a directory that is no worktree of this repository, the repository's
// main checkout, a worktree on another branch or with a detached HEAD.
func reuseWorktree(ctx context.Context, g *Git, top, path, name, branch string) (WorktreeResult, error) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		real = path
	}
	list, err := g.WorktreeList(ctx)
	if err != nil {
		return WorktreeResult{}, err
	}
	for i, w := range list {
		p := w.Path
		if r, err := filepath.EvalSymlinks(p); err == nil {
			p = r
		}
		if p != real {
			continue
		}
		if i == 0 {
			break // the main checkout is never a session worktree
		}
		if w.Branch != branch {
			on := "a detached HEAD"
			if w.Branch != "" {
				on = "branch " + w.Branch
			}
			return WorktreeResult{}, fmt.Errorf("workspace: worktree %q exists at %s on %s, not on %s; switch it back or use another name", name, path, on, branch)
		}
		res := WorktreeResult{Path: real, Name: name, Branch: branch, RepoRoot: top, Reused: true}
		if base, err := NewGit(real).run(ctx, "merge-base", "HEAD", strings.TrimSpace(HeadCommit(ctx, top))); err == nil {
			res.Base = strings.TrimSpace(base)
		}
		return res, nil
	}
	return WorktreeResult{}, fmt.Errorf("workspace: worktree path %q already exists and is not a worktree of this repository", path)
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

// LaunchWorktreesDir is the folder below base of the worktrees made for
// the repository at top when no path is given (`sxh -w`).
func LaunchWorktreesDir(base, top string) string {
	return filepath.Join(base, filepath.Base(top)+"-"+shortHash(top))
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

// ErrNoCommits is why no worktree is made from a HEAD that names no
// commit: a new repository, or a branch without a commit yet (Claude
// Code's text, 2.1.352 and 2.1.353 alike, with sxh for the product).
// A background session gets NoCommitsInPlaceText instead and edits the
// folder itself until the first commit.
var ErrNoCommits = errors.New(`Failed to resolve base branch "HEAD": git rev-parse returned no commit for HEAD (for example in a new repository, or on a branch without a commit yet), so sxh has nothing to base a worktree on. It may also be that the git that sxh runs (which may not be the one in your shell) is not working. Running git status in this repository may show more.`)

// NoCommitsInPlaceText is EnterWorktree's answer (an error result) in a
// background session whose repository has no commits yet (Claude Code
// 2.1.353, live): from then on the session's edits are accepted in the
// folder itself, until the repository's first commit.
const NoCommitsInPlaceText = "No worktree was made because this repository has no commits yet. Until its first commit, you can edit files in place, so retry any edit that was refused for lack of a worktree. If an edit is refused that way later, call EnterWorktree again. If it is still refused, the file is probably in a nested git repository: cd there, then call it."

// HasCommits reports whether HEAD of the repository that dir is in
// names a commit (false in a repository with no commits yet, and where
// git cannot tell).
func HasCommits(ctx context.Context, dir string) bool {
	_, err := NewGit(dir).run(ctx, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	return err == nil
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
	// freshMaxAge is how old the repository's last fetch (FETCH_HEAD)
	// may be before origin's default branch is fetched again; the
	// refresh gets freshFetchTimout (Claude Code 2.1.337: 86400000 and
	// 5000 ms).
	freshMaxAge      = 24 * time.Hour
	freshFetchTimout = 5 * time.Second
)

// defaultBranches are tried, in order, when origin/HEAD names no branch
// (Claude Code's list).
var defaultBranches = []string{"main", "master"}

// originDefaultBranch is the branch a fresh worktree starts from: the
// branch origin/HEAD points to when that remote branch is known here,
// else the first of main and master that is, else "main".
func originDefaultBranch(ctx context.Context, g *Git) string {
	hasRef := func(branch string) bool {
		_, err := g.run(ctx, "show-ref", "--verify", "--quiet", "refs/remotes/origin/"+branch)
		return err == nil
	}
	if sym, err := g.run(ctx, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		if b := strings.TrimPrefix(sym, "origin/"); b != sym && b != "" && hasRef(b) {
			return b
		}
	}
	for _, b := range defaultBranches {
		if hasRef(b) {
			return b
		}
	}
	return "main"
}

// ResolveBaseRef returns the start point of a new worktree branch, as
// Claude Code 2.1.337 chooses it. "head" (and any unknown mode) returns
// "": branch from the local HEAD. "fresh" (Claude Code's default)
// returns origin/<default branch>:
//
//   - when that remote branch is known here it is used; if the
//     repository's last fetch is more than a day old, it is fetched
//     first (5 s limit), and a failed fetch leaves the known ref in use;
//   - when it is not known, it is fetched: a failed fetch (no origin, no
//     network) falls back to "" (HEAD); after a fetch that succeeded the
//     ref must resolve, else an error says so. Claude Code does not fall
//     back to HEAD there: a single-branch clone of another branch, or a
//     bare clone without a fetch refspec, would silently start from the
//     wrong commit.
func ResolveBaseRef(ctx context.Context, repo, mode string) (string, error) {
	if mode == BaseRefHead {
		return "", nil
	}
	g := NewGit(repo)
	branch := originDefaultBranch(ctx, g)
	ref := "origin/" + branch
	full := "refs/remotes/" + ref
	fetch := func() error {
		fctx, cancel := context.WithTimeout(ctx, freshFetchTimout)
		defer cancel()
		_, err := g.run(fctx, "fetch", "--quiet", "origin", branch)
		return err
	}
	if _, err := g.run(ctx, "show-ref", "--verify", "--quiet", full); err == nil {
		if fetchHeadAge(ctx, g) > freshMaxAge {
			_ = fetch()
		}
		return ref, nil
	}
	if err := fetch(); err != nil {
		return "", nil // Claude Code: "fetch of origin/<branch> failed — basing worktree on local HEAD"
	}
	out, err := g.run(ctx, "show-ref", "--verify", "--hash", full)
	if err == nil && out != "" {
		return ref, nil
	}
	return "", fmt.Errorf("Failed to resolve base branch %q: %s", ref, baseRefFailure(ctx, full, out, err))
}

// fetchHeadAge is the time since the repository's last fetch (very long
// when it never fetched).
func fetchHeadAge(ctx context.Context, g *Git) time.Duration {
	dir, err := g.run(ctx, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return 1 << 62
	}
	st, err := os.Stat(filepath.Join(dir, "FETCH_HEAD"))
	if err != nil {
		return 1 << 62
	}
	return time.Since(st.ModTime())
}

// baseRefFailure words why origin's default branch did not resolve
// after a fetch that succeeded, in Claude Code's texts (its settings are
// sxh's here).
func baseRefFailure(ctx context.Context, full, out string, err error) string {
	const (
		theGit  = "the git that sxh runs (which may not be the one in your shell)"
		also    = "It may also be that " + theGit + " is not working. Running git status in this repository may show more."
		orThat  = "or that " + theGit + " is not working. Running git status in this repository may show which."
		useHead = `To start worktrees from your current HEAD instead, set worktree.baseRef to "head" in sxh settings.`
	)
	var exit *exec.ExitError
	switch {
	case err == nil:
		return "git show-ref succeeded but printed no commit id."
	case ctx.Err() != nil || strings.Contains(err.Error(), ": timed out"):
		return "git show-ref timed out."
	case !errors.As(err, &exit):
		return "git failed to start, or was stopped before it finished."
	}
	said := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(err.Error(), "git show-ref --verify --hash "+full+": "), ": "+exit.Error()))
	missing := exit.ExitCode() == 1 && said == "" || exit.ExitCode() == 128 && said == "fatal: '"+full+"' - not a valid ref"
	switch {
	case missing:
		return "the fetch from origin succeeded, but git show-ref found no such ref afterwards (for example in a single-branch clone of another branch, or a bare clone without a fetch refspec). " + useHead + " " + also
	case exit.ExitCode() == 1:
		return "git show-ref failed, and its output is not shown. The fetch from origin succeeded, so it may be that this repository has no such ref afterwards (for example a single-branch clone of another branch, or a bare clone without a fetch refspec), " + orThat + " " + useHead
	}
	line := said
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	if line == "" {
		line = "nothing"
	}
	return "git show-ref failed (git said " + line + ")."
}
