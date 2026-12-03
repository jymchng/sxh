package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /terminal-setup (TERM-19): how to get Shift+Enter for a newline in this
// terminal. sxh explains and never writes terminal or tmux configuration
// (Claude Code's command edits VS Code and iTerm2 settings).

// tmuxRun queries tmux for /terminal-setup (tests replace it).
var tmuxRun term.TmuxRunner = term.ExecTmux

func init() {
	commands.Register(&commands.Command{
		Name:        "terminal-setup",
		Description: "Set up Shift+Enter for newlines in this terminal",
		Run: func(h commands.Host, _ string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			text := m.terminalSetupText()
			return h.Push(&kit.TextPane{
				PaneID: "terminal-setup", Heading: "Terminal setup",
				Render: func(env dialogs.Env, w int) []string {
					var out []string
					for _, p := range text {
						if strings.HasPrefix(p, "$ ") {
							out = append(out, env.Theme.Render(theme.Suggestion, "    "+p[2:]))
							continue
						}
						out = append(out, term.WrapIndent(p, w, "  ", "  ")...)
					}
					return out
				},
			})
		},
	})
}

// terminalSetupText is the pane's paragraphs; "$ " lines are commands
// or configuration lines to copy.
func (m *Model) terminalSetupText() []string {
	supported, known := m.KeyDisambiguation()
	var out []string
	switch {
	case supported:
		out = append(out, "This terminal reports modified keys (kitty keyboard protocol or modifyOtherKeys): Shift+Enter inserts a newline.")
	case known:
		out = append(out, "This terminal does not tell Shift+Enter from Enter, so Enter sends. Type \\ then Enter, or Ctrl+J, for a newline.")
	default:
		out = append(out, "sxh could not tell whether this terminal reports Shift+Enter. If Shift+Enter sends, type \\ then Enter, or Ctrl+J, for a newline.")
	}
	if m.o.Term.InTmux {
		state := ""
		if v, err := tmuxRun("show-options", "-sv", "extended-keys"); err == nil && v != "" {
			state = " (now: " + v + ")"
		}
		out = append(out, "",
			"Inside tmux, Shift+Enter reaches sxh only with tmux's extended keys on"+state+". Add these lines to ~/.tmux.conf:",
			"$ set -s extended-keys on",
			"$ set -as terminal-features 'xterm*:extkeys'",
			"then reload it and reattach:",
			"$ tmux source-file ~/.tmux.conf",
			"The outer terminal must report modified keys too (kitty, WezTerm, foot, Ghostty, iTerm2 with CSI u, xterm with modifyOtherKeys).")
	} else if !supported {
		out = append(out, "",
			"Terminals that report Shift+Enter: kitty, WezTerm, foot, Ghostty, Alacritty, iTerm2 (Report keys using CSI u), Windows Terminal, and xterm with modifyOtherKeys.")
	}
	out = append(out, "", "sxh does not change terminal or tmux settings itself.")
	return out
}
