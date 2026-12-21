package application

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/workspace"
)

// ConfigBackground ("true") marks a background session: Claude Code's
// --bg job (sxh --bg sets it with session.configure). It enables the
// worktree.bgIsolation guard below.
const ConfigBackground = "background"

// ConfigBgIsolation ("none") turns the worktree.bgIsolation guard off
// for one background session and its subagents, as the setting's
// "none" does for a repository: an agents view dispatch into the shared
// workspace (sxh's /isolate shared) is a background session, as every
// dispatch of Claude Code's agents view is, that may edit the shared
// checkout. "" (or "worktree") follows the setting.
const ConfigBgIsolation = "bg_isolation"

// Background isolation (setting worktree.bgIsolation, Claude Code
// 2.1.337): in a background session, and in its subagents, a file tool
// that writes (Edit, Write) is refused while its path is in the shared
// checkout of the session's repository; a path in a linked git worktree
// (EnterWorktree, agent isolation) or outside the repository is
// accepted. "worktree" is the default; "none" turns the guard off.
const (
	bgBlockedSession  = "This background session hasn't isolated its changes yet. Call EnterWorktree first so edits land in a worktree instead of the shared checkout, then retry this edit using the worktree path (a path inside a linked git worktree is accepted; enter one that you made yourself with EnterWorktree and its `path`). (To disable this guard for this repo, set `\"worktree\": {\"bgIsolation\": \"none\"}` in .claude/settings.json.)"
	bgBlockedSubagent = "This subagent's parent bg session hasn't isolated yet, so writes to the shared checkout are blocked. Re-spawn this agent with `isolation: \"worktree\"`, have the parent call EnterWorktree before spawning, or make the edit inside a linked git worktree made for this task — paths inside a worktree are accepted. (To disable this guard for this repo, set `\"worktree\": {\"bgIsolation\": \"none\"}` in .claude/settings.json.)"
)

// bgIsolationGuard is a BeforeToolCall hook.
func (m *workspaceModule) bgIsolationGuard(ctx context.Context, c *agent.ToolCallInfo) (*tools.Result, error) {
	if c == nil || !hasWriteEffect(c.Definition) {
		return nil, nil
	}
	// The worktree tools are how a session isolates: never held.
	if n := c.Definition.Name; n == "EnterWorktree" || n == "ExitWorktree" {
		return nil, nil
	}
	p := tools.ResourceOf(c.Definition, c.Input)
	if p == "" {
		return nil, nil
	}
	s := m.s
	sess, err := s.SessionGet(ctx, c.SessionID)
	if err != nil {
		return nil, nil
	}
	root := s.bgRoot(ctx, sess)
	if root.Config[ConfigBackground] != "true" || root.Config[ConfigBgIsolation] == "none" {
		return nil, nil
	}
	// Claude Code 2.1.353 (D353-61): after EnterWorktree found no commit,
	// the background session edits the folder itself until the
	// repository's first commit.
	if root.Metadata[MetaBgInPlace] == "true" && !workspace.HasCommits(ctx, sess.WorkspacePath) {
		return nil, nil
	}
	if v, _ := s.sessionSettings(ctx, sess.ID, sess.WorkspacePath).String("worktree.bgIsolation"); v == "none" {
		return nil, nil
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(SessionCwd(sess), p)
	}
	if !inSharedCheckout(ctx, sess.WorkspacePath, filepath.Clean(p)) {
		return nil, nil
	}
	msg := bgBlockedSession
	if sess.ID != root.ID {
		msg = bgBlockedSubagent
	}
	return &tools.Result{Output: msg, IsError: true}, nil
}

// MetaBgInPlace ("true") marks a background session whose EnterWorktree
// found a repository with no commits (Claude Code 2.1.353): its edits
// land in the shared checkout until the first commit.
const MetaBgInPlace = "bg_in_place"

// bgRoot is the session a subagent's chain starts from (the session
// itself when it is not a subagent).
func (s *Services) bgRoot(ctx context.Context, sess *session.Session) *session.Session {
	root := sess
	for i := 0; i < 32 && root.Kind == session.KindSubagent && root.ParentSessionID != ""; i++ {
		parent, err := s.SessionGet(ctx, root.ParentSessionID)
		if err != nil {
			break
		}
		root = parent
	}
	return root
}

func hasWriteEffect(def tools.Definition) bool {
	for _, e := range def.Effects {
		if e == tools.EffectWrite {
			return true
		}
	}
	return false
}

// inSharedCheckout reports whether p lies in the main checkout of the
// repository the session's workspace belongs to (not in a linked
// worktree, not outside the repository).
func inSharedCheckout(ctx context.Context, ws, p string) bool {
	top, err := workspace.TopLevel(ctx, ws)
	if err != nil {
		return false // not a repository: nothing is shared
	}
	if fi, err := os.Lstat(filepath.Join(top, ".git")); err != nil || !fi.IsDir() {
		return false // the session already works in a linked worktree
	}
	dir := p
	for {
		if _, err := os.Stat(dir); err == nil {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
	if fi, err := os.Stat(dir); err == nil && !fi.IsDir() {
		dir = filepath.Dir(dir)
	}
	pt, err := workspace.TopLevel(ctx, dir)
	if err != nil {
		return false
	}
	if fi, err := os.Lstat(filepath.Join(pt, ".git")); err != nil || !fi.IsDir() {
		return false // a linked worktree
	}
	rt, _ := filepath.EvalSymlinks(top)
	rp, _ := filepath.EvalSymlinks(pt)
	return rt != "" && rt == rp && !strings.Contains(p, string(filepath.Separator)+".git"+string(filepath.Separator))
}
