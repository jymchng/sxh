package permissions

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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

// worktreeMoveText is the question about an EnterWorktree call that takes
// the session out of the managed folder ("" for other calls).
func worktreeMoveText(q Query) string {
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
	p = filepath.Clean(p)
	real, unsettled := followPath(p)
	dirs := managedWorktreeDirs(q.WorkspaceRoot)
	if !unsettled && inWorkingDirs(dirs, p) && inWorkingDirs(realDirs(dirs), real) && !oneOf(p, dirs...) {
		return ""
	}
	text := `permission-root relocation to "` + p + `"`
	if real != p {
		text += ` (resolves to "` + real + `")`
	}
	return text + " \u2014 a model-supplied worktree outside " + managedWorktrees + "/"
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
