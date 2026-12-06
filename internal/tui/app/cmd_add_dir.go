package app

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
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
// x as a working directory for this session", "Path x was not found.";
// docs/cc-parity/local-command-records.md). Without a path, /add-dir
// opens Claude Code's "Add directory to workspace" dialog (TOOL-66):
// Enter adds the typed directory (a refusal stays in the dialog), Esc
// keeps "Did not add a working directory.". /remove-dir is sxh's own.

// addDirID is the id of the /add-dir dialog.
const addDirID = "add-dir"

func init() {
	commands.Register(&commands.Command{
		Name: "add-dir", ArgHint: "[path]",
		Description: "Add a new working directory",
		Gate:        string(daemonlink.GateRoots),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			if strings.TrimSpace(args) == "" {
				return m.openAddDir()
			}
			path := m.resolveDir(args)
			return call(m, "session.add_dir", map[string]any{"session_id": m.sid(), "path": path}, func(m *Model, r workspaceRoots, err error) tea.Cmd {
				text := m.addDirOutcome(path, r, err)
				fallback := noticeFallback(text)
				if err != nil {
					// Claude Code: "Path x was not found." as a user record.
					fallback = func(m *Model) tea.Cmd { return m.failed("session.add_dir", err) }
				}
				return m.record("add-dir", args, text, recUser, fallback)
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
				m.toast("Usage: /remove-dir <path> · /status lists the directories", 5*time.Second)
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

// openAddDir opens the /add-dir dialog: a directory path field, as
// Claude Code's "Add directory to workspace".
func (m *Model) openAddDir() tea.Cmd {
	d := &kit.Input{
		InputID: addDirID, Heading: "Add directory to workspace",
		Help:        []string{"  " + kit.Dim(m.env(), "sxh will be able to read files in this directory and make edits when accept edits is on.")},
		Label:       "Directory path: ",
		Placeholder: "../other-project",
		Hint:        "Enter to add · Esc to cancel",
		Stay:        true,
	}
	d.Submit = func(v string) tea.Cmd {
		path := m.resolveDir(v)
		return call(m, "session.add_dir", map[string]any{"session_id": m.sid(), "path": path}, func(m *Model, r workspaceRoots, err error) tea.Cmd {
			// Claude Code keeps a refusal, or an exact match of a
			// working directory, in the dialog; the user edits the path.
			if err != nil || (r.Added == "" && m.exactRoot(path, r)) {
				d.Err = m.addDirOutcome(path, r, err)
				return nil
			}
			text := m.addDirOutcome(path, r, nil)
			return tea.Batch(dialogs.Close(addDirID, ""), m.record("add-dir", "", text, recUser, noticeFallback(text)))
		})
	}
	d.Cancel = func() tea.Cmd {
		const text = "Did not add a working directory."
		return m.record("add-dir", "", text, recUser, toastFallback(text, 4*time.Second))
	}
	return m.Push(d)
}

// addDirOutcome is Claude Code's text for an /add-dir result.
func (m *Model) addDirOutcome(path string, r workspaceRoots, err error) string {
	if err != nil {
		return errText(err)
	}
	if r.Added != "" {
		return "Added " + m.showPath(r.Added) + " as a working directory for this session · /remove-dir to remove it"
	}
	p := filepath.Clean(path)
	switch {
	case p == filepath.Clean(r.Primary):
		return m.showPath(path) + " is already the current working directory."
	case m.exactRoot(path, r):
		return m.showPath(path) + " is already added as a working directory."
	}
	for _, root := range r.Roots {
		if within(root, p) {
			return m.showPath(path) + " is already accessible within the additional working directory " + m.showPath(root) + "."
		}
	}
	return m.showPath(path) + " is already accessible within the current working directory " + m.showPath(r.Primary) + "."
}

// exactRoot reports whether path is the primary root or an additional one.
func (m *Model) exactRoot(path string, r workspaceRoots) bool {
	p := filepath.Clean(path)
	if p == filepath.Clean(r.Primary) {
		return true
	}
	for _, root := range r.Roots {
		if p == filepath.Clean(root) {
			return true
		}
	}
	return false
}

// within reports whether path is root or below it.
func within(root, path string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
