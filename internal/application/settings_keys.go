package application

import (
	"context"

	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/workspace"
)

// Session-level readers of Claude Code settings keys that several areas
// consult.

// FileCheckpointingEnabled reports whether file pre-images are captured
// before edits in a session, so that rewind can restore files (setting
// fileCheckpointingEnabled, Claude Code 2.1.337): a false in the managed
// settings always turns checkpointing off; in a session an interactive
// client created, the merged value applies (default true); in any other
// session (one a program started: Claude Code's SDK sessions) only the
// administrator's false applies.
func (s *Services) FileCheckpointingEnabled(ctx context.Context, sessionID string) bool {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return true
	}
	// CLAUDE_CODE_DISABLE_FILE_CHECKPOINTING (SXH_DISABLE_FILE_CHECKPOINTING)
	// of the session's environment turns checkpointing off.
	if EnvTruthy(s.SessionEnvLookup(ctx, sess.ID), "CLAUDE_CODE_DISABLE_FILE_CHECKPOINTING") {
		return false
	}
	e := s.sessionSettings(ctx, sess.ID, sess.WorkspacePath).Entry("fileCheckpointingEnabled")
	if e == nil || !e.Set {
		return true
	}
	if v, ok := e.ByScope[settings.ScopeManaged].(bool); ok && !v {
		return false
	}
	if sess.Metadata[MetaInteractive] != "true" {
		return true
	}
	v, _ := e.Value.(bool)
	return v
}

// worktreeSettings returns the worktree.* settings (Claude Code 2.1.337)
// that shape the worktrees made by --worktree (session.create with a
// worktree), EnterWorktree and agent isolation: the
// base ref mode (worktree.baseRef, else the daemon config
// worktree.base_ref), the sparse-checkout cone (worktree.sparsePaths) and
// the directories linked from the main repository
// (worktree.symlinkDirectories). snap may be nil.
func (s *Services) worktreeSettings(snap *settings.Snapshot) (baseRef string, sparse, symlinks []string) {
	baseRef = s.cfg.Worktree.BaseRef
	if v, _ := snap.String("worktree.baseRef"); v != "" {
		baseRef = v
	}
	return baseRef, snap.Strings("worktree.sparsePaths"), snap.Strings("worktree.symlinkDirectories")
}

// worktreeSpecFor fills the settings-driven fields of a worktree spec
// for a repository whose settings snap gives (Base resolved from the
// base ref mode; BaseErr when Claude Code refuses to pick one, which
// fails the creation of a new branch).
func (s *Services) worktreeSpecFor(ctx context.Context, snap *settings.Snapshot, spec workspace.WorktreeSpec) workspace.WorktreeSpec {
	mode, sparse, links := s.worktreeSettings(snap)
	spec.Base, spec.BaseErr = workspace.ResolveBaseRef(ctx, spec.Repo, mode)
	spec.SparsePaths, spec.SymlinkDirs = sparse, links
	return spec
}

// DoneMeansMergedSection is the system-prompt section of the setting
// doneMeansMerged. Claude Code 2.1.337 itself holds no prompt for it: it
// reports the value to its host app (ReadProjectSettings), which steers
// the model. sxh has no such host, so the daemon states the setting's
// own description to the model.
const DoneMeansMergedSection = "# Done means merged\n\n" +
	"The user turned on doneMeansMerged: keep working until the PR is ready for the user to merge, " +
	"a cron/Monitor is armed to resume later, or you hand the user a self-contained next step. " +
	"Do not end your turn with work that is only partly delivered."

// doneMeansMergedSection is a ContextBuilder.
func (s *Services) doneMeansMergedSection(ctx context.Context, info agent.TurnInfo) (string, error) {
	if info.SessionID == "" {
		return "", nil
	}
	if on, _ := s.sessionSettings(ctx, info.SessionID, info.WorkspacePath).Bool("doneMeansMerged"); on {
		return DoneMeansMergedSection, nil
	}
	return "", nil
}
