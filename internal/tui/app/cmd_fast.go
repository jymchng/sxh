package app

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// /fast [on|off] as Claude Code 2.1.337 (PROMPT-27, bundle pvt/uzo):
// session.fast_mode turns fast mode on, off or over (no argument), the
// daemon switching the model when it has no fast output, and the outcome
// is kept in the conversation with Claude Code's text. The choice is
// saved as settings fastMode, except under fastModePerSessionOptIn or
// without a settings store: then the text ends "(this session only)".

// gateFastMode is the daemon feature of session.fast_mode.
const gateFastMode = "fast_mode"

// fastModeResult is the session.fast_mode result.
type fastModeResult struct {
	Enabled bool   `json:"enabled"`
	Changed bool   `json:"changed"`
	Text    string `json:"text"`
}

func init() {
	commands.Register(&commands.Command{
		Name: "fast", ArgHint: "[on|off]",
		Description: "Toggle fast mode",
		Gate:        gateFastMode,
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.fastMode(args)
		},
	})
}

func (m *Model) fastMode(args string) tea.Cmd {
	mode := strings.ToLower(strings.TrimSpace(args))
	link, ctx, sid := m.o.Link, m.ctx, m.sid()
	return func() tea.Msg {
		var res fastModeResult
		err := link.Call(ctx, "session.fast_mode", map[string]any{"session_id": sid, "mode": mode}, &res)
		return later(func(m *Model) tea.Cmd {
			if err != nil {
				return m.failed("session.fast_mode", err)
			}
			text := res.Text
			var save tea.Cmd
			if res.Changed {
				if m.o.Prefs == nil || m.prefs.Bool(prefs.FastModePerSession, false) {
					text += " (this session only)"
				} else {
					save = m.setPref(prefs.FastMode, res.Enabled)
				}
			}
			return tea.Batch(save, m.record("fast", args, text, recUser, toastFallback(text, 5*time.Second)))
		})
	}
}
