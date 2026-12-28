package app

import (
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	styledlg "github.com/sxh-io/sxh/internal/tui/dialogs/outputstyle"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /output-style [style] (CMD-34). Data: output_style.list (BE-D1,
// docs/protocol/workspace.md); switching: session.configure
// {output_style}, which sxh-daemon validates and applies from the next model
// call. `default` clears the style.

func init() {
	commands.Register(&commands.Command{
		Name: "output-style", ArgHint: "[style]",
		Description: "List output styles or switch to one",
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
				// Claude Code 2.1.336 prints the styles and the usage line
				// as the command's output; there is no picker (TOOL-65).
				// The help and list words print the listing too (Claude
				// Code's yG and DOe).
				if name == "" || slices.Contains(helpWords, name) || slices.Contains(listWords, name) {
					text := l.Listing()
					return m.record("output-style", name, text, recUser, noticeLines(theme.Text, strings.Split(text, "\n")...))
				}
				s, ok := l.Find(name)
				switch {
				case !ok && styledlg.Normalize(name) != styledlg.Default:
					// Claude Code refuses a style it doesn't list.
					text := `Unknown output style "` + kit.Clean(name) + `". Available styles: ` + l.Names()
					return m.record("output-style", args, text, recUser, toastFallback(text, 6*time.Second))
				case ok && !l.CurrentMissing && styledlg.Normalize(s.Name) == styledlg.Normalize(l.CurrentName()):
					text := "Output style is already " + kit.Clean(s.Name)
					return m.record("output-style", args, text, recUser, toastFallback(text, 4*time.Second))
				case ok:
					name = s.Name // the listed spelling
				}
				return m.setOutputStyle(name, args)
			})
		},
	})
}

// setOutputStyle sends session.configure {output_style}; an unknown name
// is the daemon's error to report. args are the /output-style
// arguments. Claude Code keeps "Output style set to X" and
// its refusals ("Unknown output style …") as records
// (docs/cc-parity/local-command-records.md).
func (m *Model) setOutputStyle(name, args string) tea.Cmd {
	toast := "Set output style to " + kit.Clean(name) + " · applies from the next turn"
	if styledlg.Normalize(name) == styledlg.Default {
		toast = "Cleared the output style (default) · applies from the next turn"
	}
	return m.configureThen(map[string]any{"output_style": name}, func(m *Model) tea.Cmd {
		// Claude Code 2.1.358 (live, OWN-122) saves the typed style as
		// outputStyle in the project's settings.local.json, "default"
		// too, as the /config row does.
		var save tea.Cmd
		if m.o.Prefs != nil {
			save = m.setPrefs(prefs.Change{Pref: prefs.OutputStyle, Value: name})
		}
		return tea.Batch(save,
			m.record("output-style", args, "Output style set to "+kit.Clean(name), recUser, toastFallback(toast, 5*time.Second)))
	}, func(m *Model, err error) tea.Cmd {
		text := "Couldn't save output style: " + errText(err)
		return m.record("output-style", args, text, recUser, toastFallback(text, 6*time.Second))
	})
}
