package application

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/event"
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
