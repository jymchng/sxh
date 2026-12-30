package permissions

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/workspace"
)

// EnterWorktree and ExitWorktree (Claude Code 2.1.354, live:
// docs/cc-parity/captures/cc-2.1.354/enter-worktree). A worktree the tool
// makes, or one below the managed folder, is entered without asking in
// every mode, plan mode and dontAsk included, unless an ask rule matches.
// Another worktree the model names moves what the session may write to:
// that asks, whatever the allow rules say; bypassPermissions alone does
// not ask.
const (
	enterWorktreeTool = "EnterWorktree"
	exitWorktreeTool  = "ExitWorktree"
	// managedWorktrees is builtin.WorktreeDir.
	managedWorktrees = ".sxh-worktrees"
)

// readsInput reports the tools whose whole input the rules look at.
func readsInput(tool string) bool {
	return strings.HasPrefix(tool, "mcp__") || tool == enterWorktreeTool || tool == exitWorktreeTool
}

// enterWorktreePath is the absolute path an EnterWorktree call names (""
// for a call without one and for other tools).
func enterWorktreePath(q Query) string {
	if q.Tool != enterWorktreeTool {
		return ""
	}
	var in struct{ Path string }
	_ = json.Unmarshal(q.Input, &in)
	p := strings.TrimSpace(in.Path)
	if p == "" {
		return ""
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(shellCwd(q), p)
	}
	return filepath.Clean(p)
}

// worktreeMoveText is the question about an EnterWorktree call that takes
// the session out of the managed folder ("" for other calls).
func worktreeMoveText(q Query) string {
	p := enterWorktreePath(q)
	if p == "" {
		return ""
	}
	real, unsettled := followPath(p)
	if !unsettled && managedWorktree(q.WorkspaceRoot, real) {
		return ""
	}
	text := `permission-root relocation to "` + p + `"`
	if real != p && pathThere(real) {
		text += ` (resolves to "` + real + `")`
	}
	if dirs := realDirs(mainWorktreeDirs(q.WorkspaceRoot)); !unsettled && pathThere(real) && inWorkingDirs(dirs, real) && !oneOf(real, dirs...) {
		text += worktreeMoveOwn
	} else {
		text += worktreeMoveEnd
	}
	if q.UntrustedRepo != "" {
		text = untrustedRepoText(q.UntrustedRepo) + " This is a " + text
	}
	return text
}

// What closes worktreeMoveText: the second one for a folder kept with
// the repository's worktrees that is none of them.
const (
	worktreeMoveEnd = " \u2014 a model-supplied worktree outside " + managedWorktrees + "/"
	worktreeMoveOwn = " \u2014 a model-supplied worktree under " + managedWorktrees + "/ that this session can't confirm as its own"
)

func pathThere(p string) bool {
	_, err := os.Lstat(filepath.FromSlash(p))
	return err == nil
}

// untrustedRepoText opens the question about a worktree of a repository
// the user has not trusted (Claude Code 2.1.358, live, 2026-12-30).
func untrustedRepoText(repo string) string {
	return "You haven't trusted the repository at \u201c" + repo + "\u201d. Using a worktree of it lets its settings, hooks, and git config run commands."
}

// worktreeMoveRefusal is the same question as the model reads it where
// nobody can answer (Claude Code 2.1.358 -p, live, 2026-12-30); "" for
// another reason.
func worktreeMoveRefusal(q Query, reason string) string {
	if q.Tool != enterWorktreeTool {
		return ""
	}
	lead, rest, ok := strings.Cut(reason, "permission-root relocation to ")
	where, _, ends := strings.Cut(rest, " \u2014 a model-supplied worktree ")
	if !ok || !ends {
		return ""
	}
	if lead != "" {
		lead = strings.TrimSuffix(lead, "This is a ")
	}
	return lead + "Enter the worktree at " + where + "? This moves the session's working directory and write access there, and loads project configuration (CLAUDE.md, settings) from that location."
}

// managedWorktree reports a path that is there and in the folder of the
// worktrees sxh makes for the repository of root. Where it leads counts,
// not how it is spelled: a link from elsewhere will do (Claude Code
// 2.1.358, live, 2026-12-30; OWN-132). For a session that works in a linked worktree it must be a
// worktree of the repository too (Claude Code 2.1.358, live,
// 2026-12-30: a plain folder there asks from a `-w` session and not from
// the main folder; a path that is not there asks from both).
func managedWorktree(root, real string) bool {
	if !pathThere(real) {
		return false
	}
	in := func(dirs []string) bool {
		dirs = realDirs(dirs)
		return inWorkingDirs(dirs, real) && !oneOf(real, dirs...)
	}
	dirs := managedWorktreeDirs(root)
	kept := mainWorktreeDirs(root)
	if len(kept) == 0 {
		return in(dirs)
	}
	return (in(dirs) || in(kept)) && workspace.SameRepositoryWorktree(filepath.Dir(kept[0]), real)
}

// mainWorktreeDirs is the folder of the worktrees sxh makes for the
// repository of root when root is in a linked worktree (nil otherwise).
// A launch worktree (`-w`) is kept outside the repository: that folder
// is not above it.
func mainWorktreeDirs(root string) []string {
	if root == "" {
		return nil
	}
	main := workspace.MainFolder(root)
	if main == "" || main == workspace.WorkTreeOf(root) {
		return nil
	}
	return []string{filepath.Join(main, managedWorktrees)}
}

// untrustedWorktreeRepo is the repository of the worktree an
// EnterWorktree call names, when it is another one than the session's
// and the user has not trusted it ("" else).
func (s *Service) untrustedWorktreeRepo(ctx context.Context, q Query) string {
	p := enterWorktreePath(q)
	if p == "" || s.trustedDir == nil {
		return ""
	}
	repo := workspace.MainFolder(p)
	if repo == "" || repo == workspace.MainFolder(q.WorkspaceRoot) || s.trustedDir(ctx, repo) {
		return ""
	}
	return repo
}

// managedWorktreeDirs are the folders of the worktrees sxh makes for the
// repository of root, also when root is one of these worktrees.
func managedWorktreeDirs(root string) []string {
	if root == "" {
		return nil
	}
	root = filepath.Clean(root)
	if i := strings.Index(root+"/", "/"+managedWorktrees+"/"); i >= 0 {
		return []string{filepath.Join(root[:i], managedWorktrees)}
	}
	for d := root; ; d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return []string{filepath.Join(d, managedWorktrees)}
		}
		if d == filepath.Dir(d) {
			return nil
		}
	}
}

// WorktreeLossFunc says what work is lost when the session's worktree is
// removed ("" for none).
type WorktreeLossFunc func(ctx context.Context, sessionID string) string

// SetWorktreeLoss installs the lookup (the workspace module).
func (s *Service) SetWorktreeLoss(f WorktreeLossFunc) { s.worktreeLoss = f }

// discardsWorktree reports an ExitWorktree call that removes the worktree
// with the work in it.
func discardsWorktree(input []byte) bool {
	var in struct {
		Action  string `json:"action"`
		Discard bool   `json:"discard_changes"`
	}
	return json.Unmarshal(input, &in) == nil && in.Action == "remove" && in.Discard
}

// worktreeUnasked reports an EnterWorktree or ExitWorktree call that
// needs no answer. Throwing away work asks.
func worktreeUnasked(q Query, rs RuleSet, floor string) bool {
	if q.Tool != enterWorktreeTool && q.Tool != exitWorktreeTool || floor != "" || rs.Default == Deny || q.WorktreeLoss != "" {
		return false
	}
	return bestMatch(rs.All(), q, func(r PolicyRule) bool { return explicitAsk(&r) }) == nil
}
