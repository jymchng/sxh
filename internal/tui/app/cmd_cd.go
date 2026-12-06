package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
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
		Description: "Move this session to another directory; the conversation stays",
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			path := cdPath(args, m.o.Term.Home)
			// Claude Code 2.1.336: "Usage: /cd <path>", "Couldn't find a
			// directory at x." and "Already in x." are user records; a
			// move is the system record "Moved to x" (TOOL-69).
			if path == "" {
				const usage = "Usage: /cd <path>"
				return m.record("cd", args, usage, recUser, toastFallback(usage, 5*time.Second))
			}
			if m.gate(featureSessionMove) {
				return m.cdMove(args, path)
			}
			return call(m, "session.cwd.set", map[string]any{"session_id": m.sid(), "path": path}, func(m *Model, r cwdSet, err error) tea.Cmd {
				if err != nil {
					return m.record("cd", args, errText(err), recUser, func(m *Model) tea.Cmd { return m.failed("/cd", err) })
				}
				if !r.Changed {
					line := "Already in " + m.showPath(r.Cwd) + "."
					return m.record("cd", args, line, recUser, noticeFallback(line))
				}
				line := "Moved to " + m.showPath(r.Cwd)
				return m.record("cd", args, line, recSystem, noticeFallback(line))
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

// featureSessionMove is session.move: /cd moves the whole session.
const featureSessionMove = "session_move"

// cdAskID is the id of /cd's trust prompt.
const cdAskID = "cd-trust"

type sessionMoved struct {
	Primary  string `json:"primary"`
	Previous string `json:"previous"`
	Changed  bool   `json:"changed"`
}

// cdMove is Claude Code's /cd (TOOL-77): the whole session moves (primary
// root, working directory; instructions and settings from the next turn).
// session.move {check} refuses a bad path at once ("Couldn't find a
// directory at x.", "x isn't a directory. Did you mean y?") or reports
// "Already in x."; a directory the user has not trusted asks first
// ("Moving to a new directory:" … "No, stay put" / "Yes, move here").
func (m *Model) cdMove(args, path string) tea.Cmd {
	return call(m, "session.move", map[string]any{"session_id": m.sid(), "path": path, "check": true}, func(m *Model, r sessionMoved, err error) tea.Cmd {
		if err != nil {
			return m.record("cd", args, errText(err), recUser, func(m *Model) tea.Cmd { return m.failed("/cd", err) })
		}
		if !r.Changed {
			line := "Already in " + m.showPath(r.Primary) + "."
			return m.record("cd", args, line, recUser, noticeFallback(line))
		}
		dir := r.Primary
		link, caps := m.o.Link, m.o.Caps
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_, need, _ := TrustNeeded(ctx, link, caps, dir)
			return cdTrustMsg{args: args, dir: dir, ask: need}
		}
	})
}

// cdTrustMsg carries the trust check of a /cd target.
type cdTrustMsg struct {
	args, dir string
	ask       bool
}

func (m *Model) cdTrusted(msg cdTrustMsg) tea.Cmd {
	if !msg.ask {
		return m.cdDo(msg.args, msg.dir, false)
	}
	env := m.env()
	stay := func() tea.Cmd {
		line := "Staying in " + m.showPath(m.cwdPath())
		return tea.Batch(dialogs.Close(cdAskID, ""), m.record("cd", msg.args, line, recUser, noticeFallback(line)))
	}
	return m.Push(&kit.Menu{
		PaneID: cdAskID, Heading: env.Theme.Render(theme.Warning, "Moving to a new directory:"),
		Subtitle: []string{
			"  " + env.Theme.Render(theme.TextStrong, m.showPath(msg.dir)),
			"",
			"  This session hasn't worked here before. Is this a directory you created or one you trust?",
			"  sxh'll be able to read, edit, and execute files here.",
		},
		Sel: dialogs.NewSelect([]dialogs.Option{
			{Label: "No, stay put", Value: "no"},
			{Label: "Yes, move here", Value: "yes"},
		}),
		Hint: "Enter to confirm · Esc to cancel",
		Choose: func(o dialogs.Option) tea.Cmd {
			if o.Value != "yes" {
				return stay()
			}
			return tea.Batch(dialogs.Close(cdAskID, ""), m.cdDo(msg.args, msg.dir, true))
		},
		Cancel: stay,
	})
}

// cdDo trusts dir when asked to, then moves the session there.
func (m *Model) cdDo(args, dir string, trust bool) tea.Cmd {
	move := func(m *Model) tea.Cmd {
		return call(m, "session.move", map[string]any{"session_id": m.sid(), "path": dir}, func(m *Model, r sessionMoved, err error) tea.Cmd {
			if err != nil {
				line := "Couldn't move to " + m.showPath(dir) + ". The directory may no longer exist, or the session couldn't be moved. Staying in " + m.showPath(m.cwdPath()) + "."
				return m.record("cd", args, line, recUser, func(m *Model) tea.Cmd { return m.failed("/cd", err) })
			}
			line := "Moved to " + m.showPath(r.Primary)
			return m.record("cd", args, line, recSystem, noticeFallback(line))
		})
	}
	if !trust {
		return move(m)
	}
	return call(m, "workspace.trust.set", map[string]any{"path": dir, "trusted": true}, func(m *Model, _ json.RawMessage, err error) tea.Cmd {
		return move(m) // as Claude Code, a failure to save trust only logs
	})
}

// cwdPath is the session's working directory (its primary root when the
// shell has not moved).
func (m *Model) cwdPath() string {
	if d := m.s.Cwd(); d != "" {
		return d
	}
	return m.workspacePath()
}
