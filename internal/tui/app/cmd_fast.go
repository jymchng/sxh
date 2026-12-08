package app

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// /fast [on|off] as Claude Code 2.1.337 (PROMPT-27, bundle pvt/uzo):
// session.fast_mode turns fast mode on, off or over (no argument), the
// daemon switching the model when it has no fast output, and the outcome
// is kept in the conversation with Claude Code's text. The choice is
// saved as settings fastMode, except under fastModePerSessionOptIn or
// without a settings store: then the text ends "(this session only)".

// gateFastMode is the daemon feature of session.fast_mode.
const gateFastMode = "fast_mode"

// fastState is what model.list says of the model /fast uses.
type fastState struct {
	model   string
	preview bool
	seen    string // the provider/model model.list was last asked for
}

// fastModelName is the model /fast uses (Claude Code's r5t), "Opus"
// until model.list told.
func (m *Model) fastModelName() string {
	if fs := feature[fastState](m, "fast"); fs.model != "" {
		return fs.model
	}
	return "Opus"
}

// fastModeResult is the session.fast_mode result.
type fastModeResult struct {
	Enabled bool   `json:"enabled"`
	Changed bool   `json:"changed"`
	Text    string `json:"text"`
}

func init() {
	commands.Register(&commands.Command{
		Name: "fast", ArgHint: "[on|off]",
		Description: "Toggle fast mode (Opus)",
		Describe: func(h commands.Host) string {
			if m := modelOf(h); m != nil {
				return "Toggle fast mode (" + m.fastModelName() + ")"
			}
			return "Toggle fast mode (Opus)"
		},
		Gate: gateFastMode,
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			if strings.TrimSpace(args) == "" {
				return m.openFastPanel()
			}
			return m.fastMode(args)
		},
	})
}

func init() {
	// The model /fast names follows the session's model: model.list
	// again when the session's provider or model changes.
	RegisterChangeHook(func(m *Model, ch state.Change) tea.Cmd {
		if !ch.Session || !m.gate(gateFastMode) || !m.gate(string(daemonlink.GateModelSwitch)) {
			return nil
		}
		fs := feature[fastState](m, "fast")
		cfg := m.s.Info().Config
		key := cfg["provider"] + "/" + cfg["model"]
		if key == fs.seen {
			return nil
		}
		fs.seen = key
		return m.loadModels(nil)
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
			return tea.Batch(save, m.record("fast", args, text, recUser, toastFallback(text, 5*time.Second)), m.loadModels(nil))
		})
	}
}

// fastModeOn is the session's fast mode as the TUI knows it: its
// fast_mode key, else the saved fastMode (not under
// fastModePerSessionOptIn).
func (m *Model) fastModeOn() bool {
	switch m.s.Info().Config["fast_mode"] {
	case "true":
		return true
	case "false":
		return false
	}
	return !m.prefs.Bool(prefs.FastModePerSession, false) && m.prefs.Bool(prefs.FastMode, false)
}

// openFastPanel is /fast without an argument: Claude Code's fast mode
// panel (title, the "High-speed mode for <model>" subtitle, the ON/OFF
// row, its docs link). Up, Down, Tab, Shift+Tab or Space turn the row over, Enter
// applies it (session.fast_mode), Esc keeps the mode ("Kept Fast mode
// ON|OFF").
func (m *Model) openFastPanel() tea.Cmd {
	on := m.fastModeOn()
	model := m.fastModelName()
	title := "\u21af Fast mode"
	if feature[fastState](m, "fast").preview {
		title += " (research preview)"
	}
	row := func() dialogs.Option {
		v := "OFF"
		if on {
			v = "ON "
		}
		return dialogs.Option{Label: "Fast mode", Value: v, Detail: v}
	}
	sel := dialogs.NewSelect([]dialogs.Option{row()})
	// Claude Code's Confirmation keys: up, down, tab, space and shift+tab
	// (confirm:previous, next, nextField, toggle, cycleMode) all turn
	// the row over.
	toggle := func(key string) bool {
		switch key {
		case "tab", "space", " ", "up", "down", "shift+tab":
			on = !on
			sel.Options[0] = row()
			return true
		}
		return false
	}
	sel.HideIndexes, sel.DetailColumn = true, true
	const id = "fast"
	was := on
	return m.Push(&kit.Menu{
		PaneID: id, Heading: title,
		Subtitle:  []string{"  " + kit.Dim(m.env(), "High-speed mode for "+model+". Billed at a higher rate. Separate rate limits apply.")},
		Footer:    []string{"  " + kit.Dim(m.env(), "https://code.claude.com/docs/en/fast-mode")},
		Sel:       sel,
		Keys:      func(msg tea.KeyPressMsg) (bool, tea.Cmd) { return toggle(msg.String()), nil },
		BoundKeys: func(key string) (bool, tea.Cmd) { return toggle(key), nil },
		Choose: func(dialogs.Option) tea.Cmd {
			mode := "off"
			if on {
				mode = "on"
			}
			return tea.Batch(dialogs.Close(id, ""), m.fastMode(mode))
		},
		Cancel: func() tea.Cmd {
			text := "Kept Fast mode OFF"
			if was {
				text = "\u21af Kept Fast mode ON"
			}
			return tea.Batch(dialogs.Close(id, ""), m.record("fast", "", text, recUser, toastFallback(text, 5*time.Second)))
		},
	})
}
