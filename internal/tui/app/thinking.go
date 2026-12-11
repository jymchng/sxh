package app

import (
	"encoding/json"
	"github.com/sxh-io/sxh/internal/claudemodel"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The thinking toggle, as Claude Code 2.1.337's chat:thinkingToggle
// (Alt+T, its Dee dialog):
//
//	Thinking mode
//	Turn thinking on or off for this session.
//
//	❯ 1. On ✔   Claude will think before responding
//	  2. Off    Claude will respond without extended thinking
//
// A choice that changes the mode mid-conversation asks first ("Change
// thinking mode?"); the switch is the session's (session.configure
// thinking, never saved) and the notice "Thinking on" (suggestion
// colour) or "Thinking off" follows. A model that cannot turn thinking
// off says "Thinking can't be turned off for <model>" instead.

const (
	thinkingDialogID  = "thinking-mode"
	thinkingConfirmID = "thinking-confirm"
)

// ccEnvLookup reads a Claude Code variable for the terminal: the user
// settings' env (either name of the pair, the SXH_ one first), then the
// process environment (envx aliases).
var ccEnvLookup = envx.Lookup

func (m *Model) ccEnv(name string) (string, bool) {
	names := envx.Names(name)
	if m.prefs != nil {
		for _, n := range names {
			if raw, ok := m.prefs.Raw(prefs.U("env", n)); ok {
				var s string
				if json.Unmarshal(raw, &s) == nil && s != "" {
					return s, true
				}
			}
		}
	}
	return ccEnvLookup(name)
}

// ccEnvTrue is a Claude Code switch variable set to a true value.
func (m *Model) ccEnvTrue(name string) bool {
	v, _ := m.ccEnv(name)
	switch v {
	case "1", "true", "TRUE", "True", "yes", "on":
		return true
	}
	return false
}

// thinkingOn reports the session's thinking as the toggle shows it: the
// session switch, else MAX_THINKING_TOKENS=0 or alwaysThinkingEnabled
// false turn it off, else on.
func (m *Model) thinkingOn() bool {
	switch m.s.Info().Config["thinking"] {
	case "on":
		return true
	case "off":
		return false
	}
	if v, ok := m.ccEnv("MAX_THINKING_TOKENS"); ok && v != "" {
		return v != "0"
	}
	if m.prefs != nil {
		if raw, ok := m.prefs.Raw(prefs.AlwaysThinking); ok && string(raw) == "false" {
			return false
		}
	}
	return true
}

// currentModelInfo is the session's model in the catalogue.
func (m *Model) currentModelInfo() (state.ModelInfo, bool) {
	p, name := state.EffectiveModel(m.s)
	return state.FindModel(state.ModelCatalog(m.s), p, name)
}

// toggleThinking is Alt+T.
func (m *Model) toggleThinking() tea.Cmd {
	if !m.gate(string(daemonlink.GateThinkingToggle)) {
		return m.unavailable("thinking toggles", string(daemonlink.GateThinkingToggle))
	}
	if note := m.thinkingFixed(); note != "" {
		m.toasts.Show(note, m.now, 3*time.Second)
		return nil
	}
	current := m.thinkingOn()
	mid := m.s.LastUserItem() != nil
	check := " " + m.env().Glyphs.Check
	on, off := "On", "Off"
	if current {
		on += check
	} else {
		off += check
	}
	sel := dialogs.NewSelect([]dialogs.Option{
		{Label: on, Value: "true", Detail: "Claude will think before responding"},
		{Label: off, Value: "false", Detail: "Claude will respond without extended thinking"},
	})
	sel.DetailColumn = true
	if !current {
		sel.Cursor = 1
	}
	return m.Push(&kit.Menu{
		PaneID: thinkingDialogID, Heading: "Thinking mode",
		Subtitle: []string{"  " + m.env().Theme.Render(theme.Subtle, "Turn thinking on or off for this session.")},
		Sel:      sel,
		Hint:     "enter to select · esc to cancel",
		Choose: func(o dialogs.Option) tea.Cmd {
			want := o.Value == "true"
			closeCmd := dialogs.Close(thinkingDialogID, "")
			if mid && want != current {
				return tea.Batch(closeCmd, m.confirmThinking(want))
			}
			return tea.Batch(closeCmd, m.setThinking(want))
		},
		Cancel: func() tea.Cmd { return dialogs.Close(thinkingDialogID, "") },
	})
}

// confirmThinking is Claude Code's "Change thinking mode?" warning; Esc
// goes back to the mode list.
func (m *Model) confirmThinking(want bool) tea.Cmd {
	th := m.env().Theme
	return m.Push(&kit.Menu{
		PaneID: thinkingConfirmID, Heading: "Change thinking mode?", HeadingTok: theme.Warning, RuleTok: theme.Warning,
		Wrapped: func(env dialogs.Env, w int) []string {
			var out []string
			for _, l := range term.Wrap(env.Glyphs.Warning+" Changing thinking mode mid-conversation slows responses and may lower quality.", max(w-4, 10)) {
				out = append(out, "  "+th.Render(theme.Warning, l))
			}
			for _, l := range term.Wrap("For best results, set it at the start of a session.", max(w-4, 10)) {
				out = append(out, "  "+th.Render(theme.Subtle, l))
			}
			return out
		},
		Sel:  dialogs.NewSelect(nil),
		Hint: "enter to confirm · esc to cancel",
		Keys: func(msg tea.KeyPressMsg) (bool, tea.Cmd) {
			if msg.String() == "enter" {
				return true, tea.Batch(dialogs.Close(thinkingConfirmID, ""), m.setThinking(want))
			}
			return false, nil
		},
		BoundKeys: func(key string) (bool, tea.Cmd) {
			if key == "enter" {
				return true, tea.Batch(dialogs.Close(thinkingConfirmID, ""), m.setThinking(want))
			}
			return false, nil
		},
		Cancel: func() tea.Cmd {
			return tea.Batch(dialogs.Close(thinkingConfirmID, ""), m.toggleThinking())
		},
	})
}

// setThinking switches the session's thinking and says so.
func (m *Model) setThinking(on bool) tea.Cmd {
	v := "off"
	if on {
		v = "on"
	}
	return m.configureThen(map[string]any{"thinking": v}, func(m *Model) tea.Cmd {
		if on {
			m.toasts.ShowLead("Thinking on", theme.Suggestion, "", m.now, 3*time.Second)
		} else {
			m.toasts.Show("Thinking off", m.now, 3*time.Second)
		}
		return nil
	}, func(m *Model, err error) tea.Cmd { return m.failed("session.configure", err) })
}

// thinkingHint is Claude Code's Tab on an empty prompt with nothing to
// complete: "Use alt+t to toggle thinking".
func (m *Model) thinkingHint() {
	keys := m.keys.KeysFor(keymap.Composer, keymap.AppToggleThinking)
	if len(keys) == 0 {
		return
	}
	m.toasts.Show("Use "+keys[0]+" to toggle thinking", m.now, 3*time.Second)
}

// thinkingTabKeys: Tab on an empty prompt with nothing to complete and
// no suggestion on show gives the thinking hint.
func thinkingTabKeys(m *Model, msg tea.KeyPressMsg, _ keymap.Action) (tea.Cmd, bool) {
	if msg.String() != "tab" || !m.comp.Empty() || m.comp.MenuOpen() || m.comp.Disabled() != "" ||
		suggestUI(m).text != "" || !m.o.Role.CanSubmit() {
		return nil, false
	}
	m.thinkingHint()
	return nil, true
}

func init() { RegisterKeyHook(thinkingTabKeys) }

// thinkingFixed is "Thinking can't be turned off for <model>" when the
// session's model cannot turn thinking off (its catalogue entry, or
// Claude Code's capability of a Claude model), else "".
func (m *Model) thinkingFixed() string {
	if info, ok := m.currentModelInfo(); ok && info.RejectsDisabledThinking {
		return "Thinking can't be turned off for " + displayName(info)
	}
	if _, name := state.EffectiveModel(m.s); name != "" && claudemodel.RejectsDisabledThinking(name) {
		return "Thinking can't be turned off for " + m.currentModelLabel()
	}
	return ""
}
