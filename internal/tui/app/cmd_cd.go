package app

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /cd <path> (the /cd half of CMD-41): session.cwd.set moves the
// session's shell working directory inside its roots and keeps the
// conversation (docs/protocol/shell.md). A relative path is relative to
// the current directory, which only the daemon knows, so it is sent as
// typed; `~` is expanded here.

type cwdSet struct {
	SessionID string `json:"session_id"`
	Cwd       string `json:"cwd"`
	Primary   string `json:"primary"`
	Changed   bool   `json:"changed"`
}

func init() {
	commands.Register(&commands.Command{
		Name: "cd", ArgHint: "<path>",
		Description: "Move this session's working directory (inside its roots); the conversation stays",
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			path := cdPath(args, m.o.Term.Home)
			if path == "" {
				m.toast("Usage: /cd <path> · /add-dir lists the working directories", 5*time.Second)
				return nil
			}
			return call(m, "session.cwd.set", map[string]any{"session_id": m.sid(), "path": path}, func(m *Model, r cwdSet, err error) tea.Cmd {
				if err != nil {
					return m.failed("/cd", err)
				}
				line := "Working directory: " + m.showPath(r.Cwd)
				if !r.Changed {
					line += " (unchanged)"
				}
				return m.Push(kit.NewNotice("notice", theme.Text, line))
			})
		},
	})
}

// cdPath unquotes the argument and expands a leading ~.
func cdPath(arg, home string) string {
	p := strings.TrimSpace(arg)
	if len(p) >= 2 && (p[0] == '"' || p[0] == '\'') && p[len(p)-1] == p[0] {
		p = p[1 : len(p)-1]
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home == "" {
			home, _ = os.UserHomeDir()
		}
		if home != "" {
			p = filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}
