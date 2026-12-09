package application

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/permissions"
)

// SessionMoveResult is the result of SessionMove.
type SessionMoveResult struct {
	// Primary is the session's primary workspace root after the call and
	// Previous the one before it.
	Primary, Previous string
	// Changed is false when the session was already there.
	Changed bool
}

// SessionMove moves the whole session to dir, as Claude Code's /cd does
// (TOOL-77): its primary workspace root and its shell working directory
// become dir, from the next turn on (instructions, settings and the
// system prompt are read from there); additional roots stay. dir is
// absolute or relative to the session's working directory, and must be
// an existing directory. Refusals use Claude Code's /cd texts. It commits
// workspace.moved (action "cd") and shell.cwd_changed. check runs the
// checks and reports where the session would go without moving it.
func (s *Services) SessionMove(ctx context.Context, sessionID, dir, by string, check bool) (SessionMoveResult, error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return SessionMoveResult{}, err
	}
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return SessionMoveResult{}, invalidParams("path is required")
	}
	if strings.HasPrefix(dir, "~") {
		return SessionMoveResult{}, invalidParams("path must be absolute or relative to the working directory")
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(SessionCwd(sess), dir)
	}
	dir = filepath.Clean(dir)
	info, err := os.Stat(dir)
	if err != nil {
		return SessionMoveResult{}, invalidParams("Couldn't find a directory at %s.", dir)
	}
	if !info.IsDir() {
		return SessionMoveResult{}, invalidParams("%s isn't a directory. Did you mean %s?", dir, filepath.Dir(dir))
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return SessionMoveResult{}, invalidParams("Couldn't find a directory at %s.", dir)
	}
	if by == "" {
		by = "system"
	}
	out, err := s.RunInSession(ctx, sessionID, func(ctx context.Context) (any, error) {
		sess, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), sessionID)
		if err != nil {
			return nil, ErrNotFound
		}
		if sess.Status.Terminal() {
			return nil, fmt.Errorf("%w: session %s is %s", ErrConflict, sess.ID, sess.Status)
		}
		prev, prevCwd := sess.WorkspacePath, SessionCwd(sess)
		if prev == real && prevCwd == real {
			return SessionMoveResult{Primary: real, Previous: prev}, nil
		}
		// Claude Code's Cd rules (CMD-41), after its "Already in" answer.
		if text := s.cdRefusal(ctx, sess.ID, prev, prevCwd, dir, real); text != "" {
			return nil, invalidParams("%s", text)
		}
		if check {
			return SessionMoveResult{Primary: real, Previous: prev, Changed: true}, nil
		}
		if sess.Config == nil {
			sess.Config = map[string]string{}
		}
		sess.WorkspacePath = real
		delete(sess.Config, ConfigShellCwd)
		sess.Touch()
		_, err = s.events.Commit(ctx, sess.ID, func(tx *sqlTx) error {
			return s.repos.Sessions.UpdateTx(ctx, tx, sess)
		}, evm(event.WorkspaceMoved, map[string]any{
			"session_id": sess.ID, "action": "cd", "workspace_path": real, "previous": prev, "cwd": real, "by": by,
		}), evm(event.ShellCwdChanged, map[string]any{"session_id": sess.ID, "cwd": real, "previous": prevCwd, "by": by}))
		if err != nil {
			return nil, err
		}
		return SessionMoveResult{Primary: real, Previous: prev, Changed: true}, nil
	})
	if err != nil {
		return SessionMoveResult{}, err
	}
	return out.(SessionMoveResult), nil
}

// cdRefusal is Claude Code's answer when the session's Cd rules refuse a
// move to real, which the caller named as requested ("" when they allow
// it). A rule set that cannot be read refuses nothing new: the rules of
// the tools still apply in the new directory.
func (s *Services) cdRefusal(ctx context.Context, sessionID, workspace, cwd, requested, real string) string {
	rs, _, err := s.perms.RuleSetFor(ctx, s.db.SQL(), sessionID, workspace)
	if err != nil {
		return ""
	}
	home, _ := os.UserHomeDir()
	ch := permissions.CheckCd(requested, real, rs.All(), permissions.CdContext{WorkspaceRoot: workspace, Cwd: cwd, Home: home})
	if ch.Result == permissions.CdAllowed {
		return ""
	}
	shown := real
	if home != "" && (real == home || strings.HasPrefix(real, home+string(filepath.Separator))) {
		shown = "~" + strings.TrimPrefix(real, home)
	}
	return permissions.CdRefusal(shown, ch)
}
