package application

import (
	"context"
	"path/filepath"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/workspace"
)

// writeLimitOf is where sess may write with the file tools (Claude Code
// 2.1.358; workspace.WriteLimit): an agent isolated in a worktree and
// the agents below it, a session started in a worktree (`sxh -w`) or
// that entered one (EnterWorktree), and its agents. ok is false for a
// session without a limit: one started in a folder that happens to be a
// worktree has none, nor does its agent that switched to another one.
func (s *Services) writeLimitOf(ctx context.Context, sess *session.Session) (l workspace.WriteLimit, ok bool) {
	// from are the folders the worktree was entered from.
	var from []string
	for i := 0; sess != nil && i < 32; i++ {
		var parent *session.Session
		if sess.ParentSessionID != "" {
			parent, _ = s.SessionGet(ctx, sess.ParentSessionID)
		}
		if isolated(sess) {
			l.Own, l.Agent = sess.Metadata[MetaWorktreePath], true
			if st := worktreeSessionOf(sess); st != nil {
				l.Own = st.WorktreePath // moved by an earlier version
			}
			from = append(from, sess.Metadata[MetaWorktreeRepo])
			if parent != nil {
				from = append(from, parent.WorkspacePath)
			}
			break
		}
		if sess.Kind != session.KindSubagent || parent == nil {
			st := worktreeSessionOf(sess)
			if launch := launchWorktreeOf(sess); st == nil {
				st = launch
			} else if launch != nil {
				from = append(from, launch.OriginalPath)
			}
			if st == nil {
				return l, false
			}
			l.Own = st.WorktreePath
			from = append(from, st.OriginalPath, st.RepoRoot)
			break
		}
		sess = parent
	}
	if l.Own == "" {
		return l, false
	}
	main := workspace.MainFolder(l.Own)
	l.Closed = append(l.Closed, main)
	for _, d := range from {
		if d == "" {
			continue
		}
		l.Closed = append(l.Closed, workspace.MainFolder(d), workspace.WorkTreeOf(d))
	}
	if main != "" && s.cfg != nil && s.cfg.DataDir != "" {
		// Launch worktrees are kept outside the repository, unlike
		// Claude Code's: they are closed as those are.
		l.Closed = append(l.Closed, workspace.LaunchWorktreesDir(filepath.Join(s.cfg.DataDir, "worktrees"), main))
	}
	return l, true
}

// refuseWrite is why the file at path, absolute and cleaned, may not be
// written by a tool of the session ("" when it may; builtin.SetWriteLimit).
func (s *Services) refuseWrite(ctx context.Context, sessionID, path string) string {
	if sessionID == "" {
		return ""
	}
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return ""
	}
	l, ok := s.writeLimitOf(ctx, sess)
	if !ok {
		return ""
	}
	return l.Refusal(path)
}
