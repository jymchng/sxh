package application

import (
	"context"
	"os"
	"path/filepath"
	"sync"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/version"
)

// SessionRoot returns the main session of a session's tree: a subagent's
// (or teammate's) root, else the session itself. Claude Code runs them
// in one process, so its child processes see the main session's id.
func (s *Services) SessionRoot(ctx context.Context, sessionID string) string {
	if am := s.Agents(); am != nil {
		return am.rootOf(ctx, sessionID)
	}
	return sessionID
}

// SessionEntrypoint is a session's CLAUDE_CODE_ENTRYPOINT: its tree's
// entrypoint configuration, else "sdk-cli" for a session nobody watches
// (-p, the SDK) and "cli" for an interactive one ("" for an unknown
// session).
func (s *Services) SessionEntrypoint(ctx context.Context, sessionID string) string {
	root, unattended := s.unattendedRoot(ctx, sessionID)
	if root == nil {
		return ""
	}
	if e := root.Config[ConfigEntrypoint]; e != "" {
		return e
	}
	if unattended {
		return EntrypointHeadless
	}
	return EntrypointInteractive
}

// ChildSessionVars gathers what a session's child processes at place
// are told (envx.SessionEnv). ok is false for an unknown session.
func (s *Services) ChildSessionVars(ctx context.Context, sessionID string, place envx.Place) (envx.SessionVars, bool) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return envx.SessionVars{}, false
	}
	root, unattended := s.unattendedRoot(ctx, sessionID)
	if root == nil {
		root = sess
	}
	v := envx.SessionVars{
		SessionID:  root.ID,
		Entrypoint: s.SessionEntrypoint(ctx, sessionID),
		Attended:   !unattended,
		ProjectDir: sess.WorkspacePath,
		PID:        os.Getpid(),
		Version:    version.Version,
	}
	if place == envx.PlaceBash || place == envx.PlaceStatusLine {
		v.Effort = s.sessionEffort(sess)
	}
	if place == envx.PlaceBash {
		v.ExecPath = sxhExecPath()
	}
	return v, true
}

// ChildEnv is the KEY=VALUE list of ChildSessionVars (nil for an unknown
// session).
func (s *Services) ChildEnv(ctx context.Context, sessionID string, place envx.Place) []string {
	v, ok := s.ChildSessionVars(ctx, sessionID, place)
	if !ok {
		return nil
	}
	return envx.SessionEnv(place, v)
}

// childShellEnv is the ShellEnvProvider of the session's variables in
// its shell commands (Claude Code's Bash environment).
func (s *Services) childShellEnv(ctx context.Context, sessionID string) []string {
	return s.ChildEnv(ctx, sessionID, envx.PlaceBash)
}

// sessionEffort is the session's effective effort (its own, else the
// settings default; "" when none applies).
func (s *Services) sessionEffort(sess *session.Session) string {
	_, model := s.ModelSelection(sess)
	return s.settingsEffort(sess, model)
}

var execPath = sync.OnceValue(func() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if filepath.Base(exe) != "sxh" {
		// sxh-daemon: the sxh command beside it is the one a command
		// can run.
		if fi, err := os.Stat(filepath.Join(filepath.Dir(exe), "sxh")); err == nil && !fi.IsDir() {
			return filepath.Join(filepath.Dir(exe), "sxh")
		}
	}
	return exe
})

// sxhExecPath is CLAUDE_CODE_EXECPATH: the sxh binary beside the daemon,
// else the daemon's own executable.
func sxhExecPath() string { return execPath() }
