package app

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/keymap"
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
	closeRecorders[fastProgressID] = func(m *Model, toast string) tea.Cmd {
		if toast == "" {
			return nil
		}
		return m.record("fast", "", toast, recSystem, toastFallback(toast, 4*time.Second))
	}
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

// fastMode is typed /fast on|off: Claude Code shows "Turning fast mode
// on…" (Esc cancels: "Fast mode unchanged (cancelled)") while
// session.fast_mode runs.
func (m *Model) fastMode(args string) tea.Cmd {
	mode := strings.ToLower(strings.TrimSpace(args))
	text := "Turning fast mode off…"
	if mode == "on" {
		text = "Turning fast mode on…"
	}
	if mode != "on" && mode != "off" {
		return m.applyFastMode(args, mode, nil)
	}
	p := &fastProgress{text: text, cancellable: true}
	return tea.Batch(m.Push(p), m.applyFastMode(args, mode, p))
}

// applyFastMode sends session.fast_mode and records the outcome; p, when
// set, is the progress pane to close (a cancelled one drops the outcome).
func (m *Model) applyFastMode(args, mode string, p *fastProgress) tea.Cmd {
	link, ctx, sid := m.o.Link, m.ctx, m.sid()
	return func() tea.Msg {
		var res fastModeResult
		err := link.Call(ctx, "session.fast_mode", map[string]any{"session_id": sid, "mode": mode}, &res)
		return later(func(m *Model) tea.Cmd {
			var closeP tea.Cmd
			if p != nil {
				if p.cancelled {
					return nil
				}
				p.done = true
				closeP = dialogs.Close(fastProgressID, "")
			}
			if err != nil {
				text := "Couldn't change fast mode. Try again."
				return tea.Batch(closeP, m.record("fast", args, text, recSystem, toastFallback(text, 6*time.Second)))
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
			return tea.Batch(closeP, save, m.record("fast", args, text, recUser, toastFallback(text, 5*time.Second)), m.loadModels(nil))
		})
	}
}

// fastProgressID is the pane of a fast mode change under way.
const fastProgressID = "fast-progress"

// fastProgress is Claude Code's dim "Applying fast mode…" or, for typed
// on|off, its cancellable "Turning fast mode on…".
type fastProgress struct {
	text        string
	cancellable bool
	cancelled   bool
	done        bool
}

func (p *fastProgress) ID() string                   { return fastProgressID }
func (p *fastProgress) Placement() dialogs.Placement { return dialogs.Pane }
func (p *fastProgress) Modal() bool                  { return true }
func (p *fastProgress) Contexts() []keymap.Context   { return []keymap.Context{keymap.Select} }
func (p *fastProgress) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if (a == keymap.SelectCancel || a == keymap.AppEscape) && p.cancellable && !p.done {
		p.cancelled = true
		return true, dialogs.Close(fastProgressID, "Fast mode unchanged (cancelled)")
	}
	return true, nil
}
func (p *fastProgress) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	return true, nil
}
func (p *fastProgress) Sync(env dialogs.Env, ch state.Change) tea.Cmd { return nil }
func (p *fastProgress) Height(env dialogs.Env, w int) int             { return 1 }
func (p *fastProgress) View(env dialogs.Env, w, h int) []string {
	return []string{"  " + kit.Dim(env, p.text)}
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
	// Claude Code's row: Fast mode, ON/OFF, then dim "2x <model>
	// standard price" (A6s).
	price := "2x " + model + " standard price"
	row := func() dialogs.Option {
		v := "OFF"
		if on {
			v = "ON "
		}
		return dialogs.Option{Label: "Fast mode", Value: v, Detail: v + "  " + price}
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
			p := &fastProgress{text: "Applying fast mode…"}
			return tea.Batch(dialogs.Close(id, ""), m.Push(p), m.applyFastMode("", mode, p))
		},
		Cancel: func() tea.Cmd {
			text := "Kept Fast mode OFF"
			if was {
				text = "\u21af Kept Fast mode ON"
			}
			return tea.Batch(dialogs.Close(id, ""), m.record("fast", "", text, recSystem, toastFallback(text, 5*time.Second)))
		},
	})
}
