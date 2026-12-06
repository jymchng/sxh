package app

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /add-dir [path] and /remove-dir <path> (the /add-dir half of CMD-41):
// session.add_dir, session.remove_dir and workspace.roots (BE-D1,
// docs/protocol/workspace.md). sxh-daemon wants an absolute path of a directory
// on its host: `~` is expanded and a relative path is resolved against
// the session's workspace here; whether the directory exists is the
// daemon's call. A change applies from the next turn.

// workspaceRoots is the result of the three methods.
type workspaceRoots struct {
	Primary string   `json:"primary"`
	Roots   []string `json:"roots"`
	Added   string   `json:"added"`
	Removed string   `json:"removed"`
}

// /add-dir outcomes are user records, as in Claude Code 2.1.336 ("Added
// x as a working directory…", "Path x was not found.";
// docs/cc-parity/local-command-records.md). /remove-dir is sxh's own and
// is left as it was.

func init() {
	commands.Register(&commands.Command{
		Name: "add-dir", ArgHint: "[path]",
		Description: "Add a working directory to this session (no path: list them)",
		Gate:        string(daemonlink.GateRoots),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			if strings.TrimSpace(args) == "" {
				return call(m, "workspace.roots", map[string]any{"session_id": m.sid()}, func(m *Model, r workspaceRoots, err error) tea.Cmd {
					if err != nil {
						return m.recordFailed("add-dir", "", "workspace.roots", err)
					}
					lines := []string{m.rootsLine(r)}
					if len(r.Roots) == 0 {
						lines = append(lines, "No additional directories. /add-dir <path> adds one.")
					}
					return m.record("add-dir", "", strings.Join(lines, "\n"), recUser, noticeLines(theme.Text, lines...))
				})
			}
			path := m.resolveDir(args)
			return call(m, "session.add_dir", map[string]any{"session_id": m.sid(), "path": path}, func(m *Model, r workspaceRoots, err error) tea.Cmd {
				if err != nil {
					// Claude Code: "Path x was not found." as a user record.
					return m.record("add-dir", args, errText(err), recUser, func(m *Model) tea.Cmd { return m.failed("session.add_dir", err) })
				}
				head := m.showPath(path) + " is already inside the workspace roots: nothing changed"
				if r.Added != "" {
					head = "Added " + m.showPath(r.Added) + " as a working directory · applies from the next turn"
				}
				return m.record("add-dir", args, head+"\n"+m.rootsLine(r), recUser, noticeLines(theme.Text, head, m.rootsLine(r)))
			})
		},
	})
	commands.Register(&commands.Command{
		Name: "remove-dir", ArgHint: "<path>",
		Description: "Remove an additional working directory from this session",
		Gate:        string(daemonlink.GateRoots),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			if strings.TrimSpace(args) == "" {
				m.toast("Usage: /remove-dir <path> · /add-dir lists the directories", 5*time.Second)
				return nil
			}
			path := m.resolveDir(args)
			return call(m, "session.remove_dir", map[string]any{"session_id": m.sid(), "path": path}, func(m *Model, r workspaceRoots, err error) tea.Cmd {
				if err != nil {
					return m.failed("session.remove_dir", err)
				}
				removed := r.Removed
				if removed == "" {
					removed = path
				}
				return m.Push(kit.NewNotice("notice", theme.Text,
					"Removed "+m.showPath(removed)+" from the working directories · applies from the next turn", m.rootsLine(r)))
			})
		},
	})
}

// resolveDir turns the argument into an absolute path: quotes are
// dropped, a leading ~ is the home directory and a relative path is
// resolved against the session's workspace.
func (m *Model) resolveDir(arg string) string {
	p := strings.TrimSpace(arg)
	if len(p) >= 2 && (p[0] == '"' || p[0] == '\'') && p[len(p)-1] == p[0] {
		p = p[1 : len(p)-1]
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		home := m.o.Term.Home
		if home == "" {
			home, _ = os.UserHomeDir()
		}
		if home != "" {
			p = filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(m.workspacePath(), p)
	}
	return filepath.Clean(p)
}

func (m *Model) showPath(p string) string { return term.HomeRel(kit.Clean(p), m.o.Term.Home) }

// rootsLine lists the primary root and the additional ones.
func (m *Model) rootsLine(r workspaceRoots) string {
	parts := []string{m.showPath(r.Primary) + " (primary)"}
	for _, p := range r.Roots {
		parts = append(parts, m.showPath(p))
	}
	return "Workspace roots: " + strings.Join(parts, " · ")
}
