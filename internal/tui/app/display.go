package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/keymap"
)

// Display settings the app reads from tui.json itself (REND-19):
//
//	showTurnDuration  bool, default true: the "Worked for 10s · done 12:58"
//	                  row after each turn (Claude Code's showTurnDuration)
//	hyperlinks        bool, default: the terminal probe. Links as OSC 8
//	                  hyperlinks (true) or "text (url)" (false); the
//	                  SXH_TUI_HYPERLINKS environment variable wins
//
// /config lists and changes them (cmd_config.go).

// displayState is the display settings kept on the Model.
type displayState struct {
	// hideTurnDuration is showTurnDuration false.
	hideTurnDuration bool
}

func display(m *Model) *displayState { return feature[displayState](m, "partr.display") }

func init() {
	RegisterAttachHook(func(m *Model) tea.Cmd {
		// Read at every attach: /config saves what it changes, so the
		// file is always the current value.
		if m.settingsPath() != "" {
			f := m.loadSettings()
			display(m).hideTurnDuration = !f.Bool("showTurnDuration", true)
			// REND-21 override of the OSC 8 probe: tui.json "hyperlinks".
			if on := f.Bool("hyperlinks", true); on == f.Bool("hyperlinks", false) {
				m.o.Term.Hyperlinks = on
			}
		}
		if v, ok := lookupEnv("SXH_TUI_HYPERLINKS"); ok && v != "" {
			m.o.Term.Hyperlinks = v != "0" && v != "false" && v != "off"
		}
		return nil
	})
}

// backgroundHint is the hint under a long-running command (REND-10,
// tui/21): "ctrl+b ctrl+b (twice) to run in background" inside tmux,
// where Ctrl+B is the prefix key and must be pressed twice, and
// "ctrl+b to run in background" outside it. The key is the one bound to
// the action; the hint is empty when the action is unbound, the daemon
// cannot background a call, or this client may not ask for it.
func (m *Model) backgroundHint() string {
	if !m.gate(string(daemonlink.GateToolBackground)) || !m.o.Role.CanSubmit() {
		return ""
	}
	return m.backgroundKeyHint()
}

// backgroundKeyHint is the hint text for the key bound to ActBackground.
func (m *Model) backgroundKeyHint() string {
	ks := m.keys.KeysFor(keymap.Global, ActBackground)
	if len(ks) == 0 {
		return ""
	}
	key := ks[0]
	if key == "ctrl+b" && m.o.Term.InTmux {
		return "ctrl+b ctrl+b (twice) to run in background"
	}
	return key + " to run in background"
}
