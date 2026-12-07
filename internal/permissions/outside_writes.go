package permissions

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/session"
)

// permissions.blockWritesOutsideWorkingDirectories (Claude Code 2.1.337).
//
// When the setting is true in any settings source, the file tools that
// write (Write, Edit, NotebookEdit: sxh's write_file, edit_file,
// notebook_edit and every tool whose PathScope marks the call a write)
// refuse, in every permission mode:
//
//   - a write outside the working directories, or through a link that
//     leads outside them, except to the files sxh keeps for the session
//     (SessionPaths.WriteExempt: its plan file, its background job folder
//     and the project's auto-memory folder);
//   - a write to a settings file, inside the working directories too,
//     because a settings file can lift the block.
//
// Deny rules and the daemon's own state are checked first; no allow
// rule, grant or mode lifts the block. Shell commands, MCP tools, hooks
// and the memory tool are not limited by it. Once a session saw the
// setting on, it stays on for that session until the daemon stops, as
// Claude Code keeps it for the life of its process: a settings file
// changed during the session does not lift it.
//
// While the setting is on, the worktree tools (enter_worktree,
// exit_worktree), which move the working directory, are not offered to
// the model (internal/application).

// Texts: Claude Code's words.
const (
	// BlockedWritesReason is what a person is told about a refused write.
	BlockedWritesReason = "Writes outside the working directories are blocked (permissions.blockWritesOutsideWorkingDirectories). Add the directory with /add-dir, or remove that setting."
	// BlockedSettingsWriteReason follows the path of a refused write to
	// a settings file.
	BlockedSettingsWriteReason = "Writes to Claude Code settings files are blocked while permissions.blockWritesOutsideWorkingDirectories is on, because a settings file can lift that block. While a managed settings folder cannot be resolved, any .json file counts as one."
	blockedWritesWhy           = "the permissions.blockWritesOutsideWorkingDirectories setting blocks writes outside the working directories. Ask the user to add the directory with /add-dir, or to remove that setting."
)

// SessionPaths are the paths of one session that the write block
// treats apart.
type SessionPaths struct {
	// WriteExempt are the files and folders sxh keeps for the session
	// (absolute): writes there are not refused by the block.
	WriteExempt []string
	// SettingsFiles are the settings files that do not depend on the
	// path written (the user and managed files, sxh's and Claude Code's);
	// SettingsDirs are folders whose own path counts as a settings path
	// (the user configuration folders, the managed folders); DropInDirs
	// are folders where every .json file is a settings file (the managed
	// drop-in folders). AnyJSON: a drop-in folder could not be resolved,
	// so every .json file counts as one.
	SettingsFiles []string
	SettingsDirs  []string
	DropInDirs    []string
	AnyJSON       bool
}

// SessionPathsFunc returns the session paths of a session.
type SessionPathsFunc func(ctx context.Context, sess *session.Session) SessionPaths

// SetSessionPaths installs the session paths source.
func (s *Service) SetSessionPaths(f SessionPathsFunc) { s.sessionPaths = f }

func (s *Service) sessionPathsFor(ctx context.Context, sess *session.Session) SessionPaths {
	if s.sessionPaths == nil || sess == nil {
		return SessionPaths{}
	}
	return s.sessionPaths(ctx, sess)
}

// WritesBlocked reports whether the write block applies to a session,
// given whether its settings turn it on now. The block latches: once on
// for a session, it stays on for it, and for the subagents it starts,
// until the daemon stops.
func (s *Service) WritesBlocked(ctx context.Context, sessionID string, now bool) bool {
	s.mu.Lock()
	if now {
		if s.writeBlocked == nil {
			s.writeBlocked = map[string]bool{}
		}
		s.writeBlocked[sessionID] = true
	}
	on, some := s.writeBlocked[sessionID], len(s.writeBlocked) > 0
	s.mu.Unlock()
	if on || !some || s.repos == nil {
		return on
	}
	id := sessionID
	for depth := 0; depth < maxLineageDepth; depth++ {
		sess, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), id)
		if err != nil || sess.ParentSessionID == "" {
			return false
		}
		id = sess.ParentSessionID
		s.mu.Lock()
		on = s.writeBlocked[id]
		s.mu.Unlock()
		if on {
			return true
		}
	}
	return false
}

// fileWrite reports whether the call is a file tool's write.
func fileWrite(q Query) bool {
	return q.Path != nil && q.Path.Write && !isShellTool(q.Effects)
}

// blockedWriteReason is why the write block refuses the call ("" when it
// does not).
func blockedWriteReason(q Query) string {
	if !fileWrite(q) {
		return ""
	}
	spellings := pathSpellings(q)
	if q.Path.Outside && !within(q.Session.WriteExempt, spellings) {
		dirs := strings.Join(workingDirs(q), ", ")
		if dirs == "" {
			dirs = "every folder that the file tools may use (this session was launched with none)"
		}
		if q.Path.Real != "" && q.Path.Real != q.Path.Abs && inWorkingDirs(workingDirs(q), q.Path.Abs) {
			return fmt.Sprintf("%s resolves through a symlink to %s, which is outside %s; %s", q.Path.Abs, q.Path.Real, dirs, blockedWritesWhy)
		}
		return fmt.Sprintf("%s is outside %s; %s", q.Path.Abs, dirs, blockedWritesWhy)
	}
	if isSettingsPath(q.Session, spellings) {
		return q.Path.Abs + ": " + BlockedSettingsWriteReason
	}
	return ""
}

// within reports whether every spelling lies in one of the paths.
func within(paths, spellings []string) bool {
	if len(paths) == 0 || len(spellings) == 0 {
		return false
	}
	for _, p := range spellings {
		if !inWorkingDirs(paths, p) {
			return false
		}
	}
	return true
}

// settingsFileNames are the settings files of a project folder (.sxh or
// .claude).
var settingsFileNames = []string{"settings.json", "settings.local.json"}

// settingsFolders are the folder names that hold a project's settings.
var settingsFolders = []string{".sxh", ".claude"}

// isSettingsPath reports whether a write reaches a settings file, as
// Claude Code counts them: a project's settings file in any folder, the
// user and managed files, a .json file in a managed drop-in folder, or
// a folder that holds settings files.
func isSettingsPath(sp SessionPaths, spellings []string) bool {
	for _, p := range spellings {
		p = filepath.Clean(p)
		base, dir := filepath.Base(p), filepath.Base(filepath.Dir(p))
		for _, f := range settingsFolders {
			if base == f {
				return true
			}
			if dir == f {
				for _, n := range settingsFileNames {
					if base == n {
						return true
					}
				}
			}
		}
		if oneOf(p, sp.SettingsFiles...) || oneOf(p, sp.SettingsDirs...) || oneOf(p, sp.DropInDirs...) {
			return true
		}
		if strings.HasSuffix(p, ".json") && (sp.AnyJSON || oneOf(filepath.Dir(p), sp.DropInDirs...)) {
			return true
		}
	}
	return false
}
