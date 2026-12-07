package application

import (
	"context"

	"github.com/sxh-io/sxh/internal/settings"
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
