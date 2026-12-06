package app

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	styledlg "github.com/sxh-io/sxh/internal/tui/dialogs/outputstyle"
)

// /output-style [style] (CMD-34). Data: output_style.list (BE-D1,
// docs/protocol/workspace.md); switching: session.configure
// {output_style}, which sxh-daemon validates and applies from the next model
// call. `default` clears the style.

func init() {
	commands.Register(&commands.Command{
		Name: "output-style", ArgHint: "[style]",
		Description: "Choose how the assistant communicates (applies from the next turn)",
		Gate:        string(daemonlink.GateOutputStyles),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			name := strings.TrimSpace(args)
			return call(m, "output_style.list", map[string]any{"session_id": m.sid()}, func(m *Model, l styledlg.List, err error) tea.Cmd {
				if err != nil {
					return m.recordFailed("output-style", name, "output_style.list", err)
				}
				if name == "" {
					d := styledlg.New(l)
					d.FocusCurrent(m.env())
					return m.Push(d)
				}
				// The daemon validates the name; a listed style is sent
				// under its listed spelling.
				if s, ok := l.Find(name); ok {
					name = s.Name
				}
				return m.setOutputStyle(name, args)
			})
		},
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(styledlg.Chosen); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd { return m.setOutputStyle(msg.(styledlg.Chosen).Name, "") }
	})
}

// setOutputStyle sends session.configure {output_style}; an unknown name
// is the daemon's error to report. args are the /output-style arguments
// ("" from the picker). Claude Code keeps "Output style set to X" and
// its refusals ("Unknown output style …") as records
// (docs/cc-parity/local-command-records.md).
func (m *Model) setOutputStyle(name, args string) tea.Cmd {
	toast := "Set output style to " + kit.Clean(name) + " · applies from the next turn"
	if styledlg.Normalize(name) == styledlg.Default {
		toast = "Cleared the output style (default) · applies from the next turn"
	}
	return m.configureThen(map[string]any{"output_style": name}, func(m *Model) tea.Cmd {
		return m.record("output-style", args, "Output style set to "+kit.Clean(name), recUser, toastFallback(toast, 5*time.Second))
	}, func(m *Model, err error) tea.Cmd {
		return m.record("output-style", args, errText(err), recUser, func(m *Model) tea.Cmd { return m.failed("session.configure", err) })
	})
}
